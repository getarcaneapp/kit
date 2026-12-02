package updater

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/moby/moby/api/types/container"

	"kit.getarcane.app"
	"kit.getarcane.app/updater/digest"
	"kit.getarcane.app/updater/internal/digestcheck"
	"kit.getarcane.app/updater/pkg/utils/tagpolicy"
	"kit.getarcane.app/updater/refs"
	"kit.getarcane.app/updater/types"
)

// CheckImageUpdate discovers an image update without pulling or changing state.
// CurrentDigest should describe the image in use, not a separately cached tag.
func (s *Service) CheckImageUpdate(ctx context.Context, request types.CheckRequest) (types.CheckResult, error) {
	result, err := s.selectImageTag(ctx, "", "", request.ImageRef, request.Policy)
	if err != nil || result.Reason != "" || result.UpdateAvailable {
		return result, err
	}
	digestResult := func(currentDigest, targetDigest string, updateAvailable bool) types.CheckResult {
		return types.CheckResult{
			CurrentRef:      result.CurrentRef,
			TargetRef:       result.TargetRef,
			CurrentVersion:  result.CurrentVersion,
			TargetVersion:   result.TargetVersion,
			CurrentDigest:   currentDigest,
			TargetDigest:    targetDigest,
			UpdateType:      string(UpdateTypeDigest),
			UpdateAvailable: updateAvailable,
		}
	}
	if request.CurrentDigest != "" {
		currentDigest, normalizeErr := digest.Normalize(request.CurrentDigest)
		if normalizeErr != nil {
			return digestResult(currentDigest, "", false), normalizeErr
		}
		remote, resolveErr := s.config.RegistryDigestResolver.ImageDigest(ctx, result.CurrentRef)
		if resolveErr != nil {
			return digestResult(currentDigest, "", false), resolveErr
		}
		targetDigest, targetErr := digest.Normalize(remote)
		if targetErr != nil {
			return digestResult(currentDigest, targetDigest, false), targetErr
		}
		return digestResult(currentDigest, targetDigest, currentDigest != targetDigest), nil
	}
	dockerClient, err := s.dockerClient(ctx)
	if err != nil {
		return digestResult("", "", false), err
	}
	check := digestcheck.NewChecker(digestcheck.CheckerConfig{
		DockerClient:   dockerClient,
		DigestResolver: s.config.RegistryDigestResolver,
		Logger:         s.logger,
	}).CheckImageNeedsUpdate(ctx, result.CurrentRef)
	return digestResult(check.LocalDigest, check.RemoteDigest, check.Error == nil && check.NeedsUpdate), check.Error
}

func (s *Service) selectImageTag(ctx context.Context, containerID, imageID, imageRef string, policy types.Policy) (types.CheckResult, error) {
	if err := ctx.Err(); err != nil {
		return types.CheckResult{
			ContainerID: containerID,
			CurrentRef:  imageRef,
			TargetRef:   imageRef,
		}, err
	}
	if refs.IsImmutableReference(imageRef) {
		return types.CheckResult{
			ContainerID: containerID,
			CurrentRef:  imageRef,
			TargetRef:   imageRef,
			Reason:      "immutable image reference",
		}, nil
	}
	parsed, err := refs.NormalizeReference(imageRef)
	if err != nil {
		return types.CheckResult{
			ContainerID: containerID,
			CurrentRef:  imageRef,
			TargetRef:   imageRef,
		}, err
	}
	unchanged := types.CheckResult{
		ContainerID: containerID,
		CurrentRef:  parsed.NormalizedRef,
		TargetRef:   parsed.NormalizedRef,
	}
	policy, err = tagpolicy.Resolve(imageRef, policy)
	if err != nil {
		return unchanged, err
	}
	if policy.Strategy == "digest" {
		return unchanged, nil
	}
	tags, err := s.config.RegistryTagLister.ListTags(ctx, parsed.NormalizedRef)
	if err != nil {
		return unchanged, fmt.Errorf("list image tags: %w", err)
	}
	currentVersion, candidates, err := tagpolicy.Candidates(parsed.Tag, tags, policy)
	if err != nil {
		return unchanged, err
	}
	selected := tagpolicy.Candidate{Tag: parsed.Tag, Version: currentVersion}
	for _, candidate := range candidates {
		if s.config.TagCandidateFilter == nil {
			selected = candidate
			break
		}
		targetRef := parsed.RegistryHost + "/" + parsed.Repository + ":" + candidate.Tag
		accepted, acceptErr := s.config.TagCandidateFilter.AcceptTag(ctx, types.TagCandidate{
			CurrentRef: parsed.NormalizedRef,
			TargetRef:  targetRef,
			ImageID:    imageID,
		})
		if acceptErr != nil && ctx.Err() != nil {
			return unchanged, ctx.Err()
		}
		if acceptErr != nil {
			s.logger.DebugContext(ctx, "tag candidate filter failed; keeping candidate", "targetRef", targetRef, "error", acceptErr)
		}
		if accepted || acceptErr != nil {
			selected = candidate
			break
		}
	}
	return types.CheckResult{
		ContainerID:     containerID,
		CurrentRef:      parsed.NormalizedRef,
		TargetRef:       parsed.RegistryHost + "/" + parsed.Repository + ":" + selected.Tag,
		CurrentVersion:  currentVersion,
		TargetVersion:   selected.Version,
		UpdateType:      kit.Ternary(selected.Tag != parsed.Tag, string(UpdateTypeTag), ""),
		UpdateAvailable: selected.Tag != parsed.Tag,
	}, nil
}

// CheckContainerUpdate inspects one container and returns its current policy's
// candidate. It does not write pending records or change Docker resources.
func (s *Service) CheckContainerUpdate(ctx context.Context, containerID string) (types.CheckResult, error) {
	dockerClient, err := s.dockerClient(ctx)
	if err != nil {
		return types.CheckResult{}, err
	}
	inspect, err := inspectContainerForAction(ctx, dockerClient, containerID)
	if err != nil {
		return types.CheckResult{}, err
	}
	excluded, err := s.excludedContainerSet(ctx, enforceSettingsExclusions)
	if err != nil {
		return types.CheckResult{ContainerID: cmp.Or(inspect.ID, containerID)}, err
	}
	if reason := s.containerEligibility(inspect, excluded, enforceSettingsExclusions); reason != "" {
		return types.CheckResult{ContainerID: cmp.Or(inspect.ID, containerID), Reason: reason}, nil
	}
	imageRef, inspectedImage := resolveContainerImageRef(ctx, dockerClient, "", inspect)
	result, err := s.selectImageTag(ctx, inspect.ID, inspect.Image, cmp.Or(imageRef, inspect.Config.Image), s.config.LabelPolicy.TagPolicy(inspect.Config.Labels))
	if err != nil || result.Reason != "" || result.UpdateAvailable {
		return result, err
	}
	// Compare the running image, even if the configured tag is cached at a newer digest.
	if inspectedImage == nil {
		imgResult, inspectErr := dockerClient.ImageInspect(ctx, inspect.Image)
		if inspectErr != nil {
			return result, inspectErr
		}
		inspectedImage = &imgResult.InspectResponse
	}
	remote, err := s.config.RegistryDigestResolver.ImageDigest(ctx, result.CurrentRef)
	if err != nil {
		return result, err
	}
	targetDigest, err := digest.Normalize(remote)
	if err != nil {
		return result, err
	}
	localDigests := digestcheck.RepoDigests(inspectedImage.RepoDigests, result.CurrentRef)
	return types.CheckResult{
		ContainerID:    result.ContainerID,
		CurrentRef:     result.CurrentRef,
		TargetRef:      result.TargetRef,
		CurrentVersion: result.CurrentVersion,
		TargetVersion:  result.TargetVersion,
		CurrentDigest: func() string {
			switch {
			case slices.Contains(localDigests, targetDigest):
				return targetDigest
			case len(localDigests) > 0:
				return localDigests[0]
			}
			return inspectedImage.ID
		}(),
		TargetDigest:    targetDigest,
		UpdateType:      string(UpdateTypeDigest),
		UpdateAvailable: !slices.Contains(localDigests, targetDigest),
	}, nil
}

// containerEligibility reports why a container cannot be updated, or "" when it can; policy decides
// whether the updater opt-out label and the excluded set, from excludedContainerSet, apply on top of the
// Swarm and config checks.
func (s *Service) containerEligibility(inspect container.InspectResponse, excluded map[string]bool, policy exclusionPolicy) string {
	if inspect.Config == nil {
		return "container config unavailable"
	}
	return s.eligibilityReason(inspect.ID, []string{inspect.Name}, inspect.Config.Labels, excluded, policy)
}

func (s *Service) eligibilityReason(id string, names []string, labels map[string]string, excluded map[string]bool, policy exclusionPolicy) string {
	if s.config.LabelPolicy.IsSwarmTask(labels) && !s.isSelfUpdateCandidate(id, labels) {
		return "swarm service; update at the service level"
	}
	if reason := s.config.LabelPolicy.UnmanagedReason(labels); reason != "" {
		return reason
	}
	if policy == ignoreSettingsExclusions {
		return ""
	}
	if s.config.LabelPolicy.IsUpdateDisabled(labels) {
		return "updates disabled by label"
	}
	if isExcluded(excluded, id, names...) {
		return "container excluded by settings"
	}
	return ""
}
