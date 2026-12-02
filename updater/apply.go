package updater

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/moby/moby/client"

	"kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/updater/internal/digestcheck"
	"kit.getarcane.app/updater/internal/match"
	"kit.getarcane.app/updater/refs"
)

// ApplyPending applies pending image updates from the configured PendingStore.
func (s *Service) ApplyPending(ctx context.Context, opts Options) (out *Result, err error) {
	out, finish := newTimedResult()
	defer finish(&err)

	records, err := s.config.PendingStore.PendingImageUpdates(ctx)
	if err != nil {
		return nil, fmt.Errorf("query pending image updates: %w", err)
	}
	if slices.ContainsFunc(records, func(record ImageUpdateRecord) bool {
		return record.NeedsUpdate() && (record.IsTagUpdate() || record.ContainerID != "")
	}) {
		return out, s.applyTargetedRecords(ctx, records, opts, out)
	}
	if !slices.ContainsFunc(records, ImageUpdateRecord.NeedsUpdate) {
		return out, nil
	}
	usedImages, err := s.usedImages(ctx, exclusionPolicy(!opts.IgnoreSettingsExclusions))
	if err != nil {
		return nil, fmt.Errorf("collect used images: %w", err)
	}
	if len(usedImages) == 0 {
		return out, nil
	}

	dockerClient, dockerErr := s.dockerClient(ctx)
	digestChecker := digestcheck.NewChecker(digestcheck.CheckerConfig{
		DockerClient:   dockerClient,
		DigestResolver: s.config.RegistryDigestResolver,
		Logger:         s.logger,
	})
	var plans []updatePlan
	for _, record := range records {
		oldRef := record.ImageRef()
		oldNorm := refs.NormalizeImageUpdateRef(oldRef)
		if !record.NeedsUpdate() || oldRef == "" {
			continue
		}
		if oldNorm == "" {
			s.logger.DebugContext(ctx, "skipping invalid pending image reference", "imageRef", oldRef)
			continue
		}
		if _, used := usedImages[oldNorm]; used {
			oldIDs, _ := digestChecker.GetImageIDsForRef(ctx, oldRef)
			plans = append(plans, updatePlan{
				record: record,
				oldRef: oldRef,
				newRef: record.NewImageRef(),
				oldIDs: match.AppendImageUpdateRecordIDToOldIDs(oldIDs, record.ID),
			})
		}
	}
	if len(plans) == 0 {
		return out, nil
	}
	if dockerErr != nil && !opts.DryRun {
		return nil, dockerErr
	}

	oldIDToNewRef := map[string]string{}
	oldRefToNewRef := map[string]string{}
	for i := range plans {
		plan := &plans[i]
		status, message := s.applyUpdatePlan(ctx, digestChecker, plan, opts)
		s.appendRecordedResult(ctx, out, ResourceResult{
			ResourceID:      plan.oldRef,
			ResourceName:    plan.oldRef,
			ResourceType:    ResourceTypeImage,
			Status:          status,
			UpdateAvailable: status == StatusUpdated,
			UpdateApplied:   status == StatusUpdated,
			OldImage:        plan.oldRef,
			NewImage:        plan.newRef,
			Error:           message,
		})
		switch status {
		case StatusUpdated:
			for _, oldID := range plan.oldIDs {
				oldIDToNewRef[oldID] = plan.newRef
			}
			oldRefToNewRef[plan.oldRef] = plan.newRef
		case StatusUpToDate:
			// The local tag already points at the latest image, but a running container may still hold an older ID.
			oldRefToNewRef[plan.oldRef] = plan.newRef
		}
	}

	// Containers still on a replaced image are restarted; a failed restart keeps its plan's record.
	// This image-wide path pulls every record first because containers are found by old image ID after
	// the pull; container-scoped and tag records go through applyTargetedRecords, one unit at a time.
	var restarted []ResourceResult
	if len(oldIDToNewRef) > 0 || len(oldRefToNewRef) > 0 {
		restarted, err = s.RestartContainersUsingOldImages(ctx, RestartTargets{
			ByOldID:                  oldIDToNewRef,
			ByOldRef:                 oldRefToNewRef,
			Force:                    opts.Force,
			IgnoreSettingsExclusions: opts.IgnoreSettingsExclusions,
		})
		for _, item := range restarted {
			s.appendRecordedResult(ctx, out, item)
		}
		if err != nil {
			return out, err
		}
	}
	for _, plan := range plans {
		newRef := refs.NormalizeImageUpdateRef(plan.newRef)
		restartIncomplete := slices.ContainsFunc(restarted, func(item ResourceResult) bool {
			return (item.Status == StatusFailed || item.Status == StatusSkipped) && newRef != "" && refs.NormalizeImageUpdateRef(item.NewImage) == newRef
		})
		switch {
		case !plan.pulled:
		case restartIncomplete:
			s.logger.WarnContext(ctx, "keeping image update record after incomplete container restart", "imageRef", plan.oldRef, "newRef", plan.newRef)
		default:
			if clearErr := s.config.PendingStore.ClearImageUpdateRecord(ctx, plan.record); clearErr != nil {
				s.logger.WarnContext(ctx, "failed to clear image update record", "imageRef", plan.oldRef, "error", clearErr)
			}
		}
	}
	return out, nil
}

// applyUpdatePlan pulls a plan's new reference unless it is already current, then reports whether any old
// image ID is still stale. It marks plan.pulled once the target image is present.
func (s *Service) applyUpdatePlan(ctx context.Context, digestChecker *digestcheck.Checker, plan *updatePlan, opts Options) (ResourceStatus, string) {
	if opts.DryRun {
		return StatusSkipped, ""
	}
	upToDate := !opts.Force && func() bool {
		imageRef := refs.NormalizeImageUpdateRef(plan.newRef)
		if knownDigest := strings.TrimSpace(kit.FromPtr(plan.record.LatestDigest)); plan.record.IsDigestUpdate() && knownDigest != "" {
			check := digestChecker.CheckImageMatchesKnownDigest(ctx, imageRef, knownDigest)
			return check.Error == nil && !check.NeedsUpdate
		}
		check := digestChecker.CheckImageNeedsUpdate(ctx, imageRef)
		return check.CheckedViaAPI && check.Error == nil && !check.NeedsUpdate
	}()
	if !upToDate {
		if err := s.config.ImagePuller.PullImage(ctx, plan.newRef, nil); err != nil {
			return StatusFailed, fmt.Sprintf("pull failed: %v", err)
		}
	}
	plan.pulled = true

	if targetIDs, targetErr := digestChecker.GetImageIDsForRef(ctx, plan.newRef); targetErr == nil && !opts.Force {
		matched := slices.ContainsFunc(plan.oldIDs, func(id string) bool { return slices.Contains(targetIDs, id) })
		plan.oldIDs = slices.DeleteFunc(plan.oldIDs, func(id string) bool { return id == "" || slices.Contains(targetIDs, id) })
		if len(plan.oldIDs) == 0 && matched {
			return StatusUpToDate, kit.Ternary(upToDate, "image already up to date", "image digest unchanged after pull")
		}
	}
	return StatusUpdated, ""
}

func (s *Service) dockerClient(ctx context.Context) (*client.Client, error) {
	dockerClient, err := s.config.DockerClientProvider.DockerClient(ctx)
	if err == nil && dockerClient == nil {
		err = ErrNilDockerClient
	}
	if err != nil {
		return nil, fmt.Errorf("docker connect: %w", err)
	}
	return dockerClient, nil
}

// usedImages returns the normalized references of images that running, eligible containers use.
func (s *Service) usedImages(ctx context.Context, exclusions exclusionPolicy) (map[string]struct{}, error) {
	if s.config.UsedImageCollector != nil {
		return s.config.UsedImageCollector.UsedImages(ctx)
	}
	dockerClient, err := s.dockerClient(ctx)
	if err != nil {
		return nil, err
	}
	excluded, err := s.excludedContainerSet(ctx, exclusions)
	if err != nil {
		return nil, err
	}
	listResult, err := dockerClient.ContainerList(ctx, client.ContainerListOptions{All: false})
	if err != nil {
		return nil, err
	}

	out := map[string]struct{}{}
	for _, summary := range listResult.Items {
		if s.eligibilityReason(summary.ID, summary.Names, summary.Labels, excluded, exclusions) != "" {
			continue
		}
		if imageRef := refs.NormalizeImageUpdateRef(summary.Image); imageRef != "" && !refs.IsImageIDLikeReference(summary.Image) {
			out[imageRef] = struct{}{}
			continue
		}
		inspectResult, inspectErr := compat.ContainerInspectWithCompatibility(ctx, dockerClient, summary.ID, client.ContainerInspectOptions{})
		inspect := withConfiguredImage(inspectResult.Container)
		if inspectErr != nil || inspect.Config == nil ||
			(exclusions == enforceSettingsExclusions && s.config.LabelPolicy.IsUpdateDisabled(inspect.Config.Labels)) {
			continue
		}
		candidates := []string{inspect.Config.Image}
		if imageInspect, imageErr := dockerClient.ImageInspect(ctx, inspect.Image); imageErr == nil {
			candidates = append(candidates, imageInspect.RepoTags...)
		}
		for _, candidate := range candidates {
			if normalized := refs.NormalizeImageUpdateRef(candidate); normalized != "" {
				out[normalized] = struct{}{}
			}
		}
	}
	return out, nil
}

// excludedContainerSet loads the settings exclusions once per run, or none when policy ignores them.
func (s *Service) excludedContainerSet(ctx context.Context, policy exclusionPolicy) (map[string]bool, error) {
	excluded := map[string]bool{}
	if s.config.Settings == nil || policy == ignoreSettingsExclusions {
		return excluded, nil
	}
	names, err := s.config.Settings.ExcludedContainers(ctx)
	if err != nil {
		return nil, err
	}
	for _, name := range kit.TrimNonEmpty(names) {
		excluded[name] = true
	}
	return excluded, nil
}
