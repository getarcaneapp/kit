package updater

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	"github.com/moby/docker-image-spec/specs-go/v1"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/updater/internal/compose"
	"kit.getarcane.app/updater/internal/digestcheck"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/refs"
)

// UpdateContainer updates a single Docker container by pulling its latest image and recreating it.
func (s *Service) UpdateContainer(ctx context.Context, containerID string, opts Options) (out *Result, err error) {
	out, finish := newTimedResult()
	defer finish(&err)

	dockerClient, err := s.dockerClient(ctx)
	if err != nil {
		return nil, err
	}
	inspect, err := inspectContainerForAction(ctx, dockerClient, containerID)
	if err != nil {
		return nil, err
	}
	containerLabels := labelsFromInspect(inspect)
	target := mobyContainer.Summary{
		ID:      cmp.Or(inspect.ID, strings.TrimSpace(containerID)),
		Names:   kit.Ternary(inspect.Name != "", []string{inspect.Name}, nil),
		Image:   kit.FromPtr(inspect.Config).Image,
		ImageID: inspect.Image,
		Labels:  containerLabels,
	}
	name := containerSummaryName(target)
	endContainerUpdate, err := s.BeginContainerUpdate(target.ID)
	if err != nil {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusSkipped, err.Error()))
		return out, nil
	}
	defer endContainerUpdate()
	defer s.BeginProjectUpdate(docker.ComposeProjectLabel(containerLabels))()

	excluded, err := s.excludedContainerSet(ctx, exclusionPolicy(!opts.IgnoreSettingsExclusions))
	if err != nil {
		return out, err
	}
	reason := s.containerEligibility(inspect, excluded, exclusionPolicy(!opts.IgnoreSettingsExclusions))
	if proxy := dockerProxyContainerName(dockerClient.DaemonHost()); reason == "" && proxy != "" && isExcluded(map[string]bool{proxy: true}, target.ID, target.Names...) {
		reason = "docker proxy container"
	}
	if reason == "" && refs.IsImmutableReference(inspect.Config.Image) {
		reason = "immutable image reference"
	}
	if reason != "" {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusSkipped, reason))
		return out, nil
	}
	imageRef, _ := resolveContainerImageRef(ctx, dockerClient, target.Image, inspect)
	normalizedRef := refs.NormalizeImageUpdateRef(imageRef)
	if normalizedRef == "" {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusSkipped, "unable to resolve a pullable image reference for container"))
		return out, nil
	}

	selection, selectionErr := s.selectImageTag(ctx, "", inspect.Image, normalizedRef, s.config.LabelPolicy.TagPolicy(containerLabels))
	if selectionErr != nil {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusFailed, selectionErr.Error()))
		return out, nil
	}
	tagChanged := selection.UpdateAvailable && selection.UpdateType == string(UpdateTypeTag)
	normalizedRef = selection.TargetRef
	if _, preflightErr := s.preflightComposeImage(ctx, target.ID, inspect, normalizedRef, nil); preflightErr != nil {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusFailed, preflightErr.Error()))
		return out, nil
	}
	if opts.DryRun {
		s.appendRecordedResult(ctx, out, ResourceResult{
			ResourceID:      target.ID,
			ResourceName:    name,
			ResourceType:    ResourceTypeContainer,
			Status:          StatusSkipped,
			UpdateAvailable: selection.UpdateAvailable,
			OldImage:        imageRef,
			NewImage:        normalizedRef,
		})
		return out, nil
	}

	if pullErr := s.config.ImagePuller.PullImage(ctx, normalizedRef, nil); pullErr != nil {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusFailed, fmt.Sprintf("pull failed: %v", pullErr)))
		return out, nil
	}

	changed, compareErr := digestcheck.NewChecker(digestcheck.CheckerConfig{DockerClient: dockerClient, Logger: s.logger}).CompareWithPulled(ctx, inspect.Image, normalizedRef)
	// Without a comparison nothing shows the container is stale, so only a forced digest update recreates it.
	if compareErr != nil && (tagChanged || !opts.Force) {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusFailed, compareErr.Error()))
		return out, nil
	}
	if compareErr == nil && !changed && !opts.Force && !tagChanged {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusSkipped, "image digest unchanged after pull"))
		s.clearPendingRecord(ctx, dockerClient, target.ID, normalizedRef)
		return out, nil
	}

	selfUpdate := s.isSelfUpdateCandidate(target.ID, containerLabels)
	updateErr := func() error {
		if selfUpdate {
			return s.triggerSelfUpdate(ctx, target.ID, name, normalizedRef, containerLabels)
		}
		return s.updateComposeOrStandalone(ctx, target, inspect, normalizedRef)
	}()
	if updateErr != nil {
		s.appendRecordedResult(ctx, out, containerResult(target.ID, name, StatusFailed, updateErr.Error()))
		return out, nil
	}
	s.appendRecordedResult(ctx, out, ResourceResult{
		ResourceID:      target.ID,
		ResourceName:    name,
		ResourceType:    ResourceTypeContainer,
		Status:          StatusUpdated,
		UpdateAvailable: true,
		UpdateApplied:   true,
		OldImage:        inspect.Image,
		NewImage:        normalizedRef,
	})
	if !selfUpdate {
		_ = s.notify(ctx, target.ID, name, imageRef, inspect.Image, normalizedRef)
	}
	s.clearPendingRecord(ctx, dockerClient, target.ID, normalizedRef)
	return out, nil
}

// clearPendingRecord clears the stored records an applied update satisfied, matching NewImageRef so a
// re-pulled old tag leaves its tag update pending. Unscoped digest records stay pending while another
// running container still uses an outdated image for that ref.
func (s *Service) clearPendingRecord(ctx context.Context, dockerClient *mobyClient.Client, containerID, imageRef string) {
	normalized := refs.NormalizeImageUpdateRef(imageRef)
	if normalized == "" {
		return
	}
	clearDetached, cancelDetached := s.detachedCtx(ctx)
	defer cancelDetached()
	clearCtx, cancelClear := s.opCtx(clearDetached)
	defer cancelClear()

	records, err := s.config.PendingStore.PendingImageUpdates(clearCtx)
	if err != nil {
		s.logger.WarnContext(clearCtx, "failed to load pending records to clear applied update", "imageRef", imageRef, "error", err)
		return
	}
	siblingChecked, hasOutdatedSibling := false, false
	for _, record := range records {
		if (record.ContainerID != "" && record.ContainerID != containerID) ||
			(record.IsTagUpdate() && record.ContainerID == "") ||
			refs.NormalizeImageUpdateRef(record.NewImageRef()) != normalized {
			continue
		}
		if record.ContainerID == "" && dockerClient != nil {
			if !siblingChecked {
				hasOutdatedSibling = s.hasOutdatedSiblingForRef(clearCtx, dockerClient, containerID, normalized)
				siblingChecked = true
			}
			if hasOutdatedSibling {
				continue
			}
		}
		if err = s.config.PendingStore.ClearImageUpdateRecord(clearCtx, record); err != nil {
			s.logger.WarnContext(clearCtx, "failed to clear applied update record", "imageRef", imageRef, "error", err)
		}
	}
}

func (s *Service) hasOutdatedSiblingForRef(ctx context.Context, dockerClient *mobyClient.Client, updatedID, normalizedRef string) bool {
	pulledImg, err := dockerClient.ImageInspect(ctx, normalizedRef)
	if err != nil {
		return true
	}
	listed, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: false})
	if err != nil {
		return true
	}
	for _, cnt := range listed.Items {
		if cnt.ID == updatedID || cnt.ImageID == pulledImg.ID {
			continue
		}
		if labels.IsUpdateDisabled(cnt.Labels) || labels.IsSwarmTask(cnt.Labels) {
			continue
		}
		if refs.NormalizeImageUpdateRef(cnt.Image) == normalizedRef {
			return true
		}
	}
	return false
}

func inspectContainerForAction(ctx context.Context, dockerClient *mobyClient.Client, containerID string) (mobyContainer.InspectResponse, error) {
	id := strings.TrimSpace(containerID)
	if id == "" {
		return mobyContainer.InspectResponse{}, fmt.Errorf("%w: %s", ErrContainerNotFound, containerID)
	}
	inspectResult, err := compat.ContainerInspectWithCompatibility(ctx, dockerClient, id, mobyClient.ContainerInspectOptions{})
	if err != nil {
		if errdefs.IsNotFound(err) {
			return mobyContainer.InspectResponse{}, fmt.Errorf("%w: %s", ErrContainerNotFound, containerID)
		}
		return mobyContainer.InspectResponse{}, fmt.Errorf("inspect container: %w", err)
	}
	return withConfiguredImage(inspectResult.Container), nil
}

func resolveContainerImageRef(ctx context.Context, dockerClient *mobyClient.Client, summaryImage string, inspect mobyContainer.InspectResponse) (string, *mobyImage.InspectResponse) {
	configImage := kit.FromPtr(inspect.Config).Image
	if refs.IsImmutableReference(configImage) {
		return "", nil
	}
	if imageRef := refs.PullableImageRef(summaryImage, configImage, nil); imageRef != "" {
		return imageRef, nil
	}
	if inspect.Image == "" {
		return "", nil
	}
	imageInspect, err := dockerClient.ImageInspect(ctx, inspect.Image)
	if err != nil {
		return "", nil
	}
	return refs.PullableImageRef(summaryImage, configImage, imageInspect.RepoTags), &imageInspect.InspectResponse
}

// updateComposeOrStandalone applies newRef through the container's Compose project when it resolves,
// and recreates the container standalone otherwise.
func (s *Service) updateComposeOrStandalone(ctx context.Context, target mobyContainer.Summary, inspect mobyContainer.InspectResponse, newRef string) error {
	containerLabels := labelsFromInspect(inspect)
	if s.isSelfUpdateCandidate(target.ID, containerLabels) {
		return ErrSelfUpdateContainer
	}
	projectName, serviceName := docker.ComposeProjectLabel(containerLabels), docker.ComposeServiceLabel(containerLabels)
	if isComposeTagChange(&inspect, newRef) {
		projectID, err := s.preflightComposeImage(ctx, target.ID, inspect, newRef, nil)
		if err != nil {
			return err
		}
		adapter, _ := s.config.ProjectUpdater.(ProjectImageUpdater)
		opCtx, cancel := s.opCtx(ctx)
		err = adapter.UpdateServiceImages(opCtx, projectID, map[string]ServiceImageChange{
			serviceName: {ExpectedRef: inspect.Config.Image, TargetRef: newRef},
		})
		cancel()
		if err != nil {
			return fmt.Errorf("update compose service %s/%s image: %w", projectName, serviceName, err)
		}
		dockerClient, err := s.dockerClient(ctx)
		if err != nil {
			return err
		}
		verifyCtx, cancelVerify := s.opCtx(ctx)
		defer cancelVerify()
		return verifyComposeService(verifyCtx, dockerClient, projectName, serviceName, "", newRef)
	}
	if projectName != "" && serviceName != "" {
		project, err := s.lookupComposeProject(ctx, nil, projectName)
		if err == nil {
			// Never fall back once Compose owns the update, or a standalone recreate could clobber a partial up.
			opCtx, cancel := s.opCtx(ctx)
			err = s.config.ProjectUpdater.UpdateServices(opCtx, project.ID, []string{serviceName})
			cancel()
			if err != nil {
				return err
			}
			dockerClient, clientErr := s.dockerClient(ctx)
			if clientErr != nil {
				return clientErr
			}
			verifyCtx, cancelVerify := s.opCtx(ctx)
			defer cancelVerify()
			return verifyComposeDigestUpdate(verifyCtx, dockerClient, projectName, serviceName, inspect.Image, newRef)
		}
		s.logger.WarnContext(ctx, "compose project not resolved; falling back to standalone container update",
			"container", containerSummaryName(target),
			"project", projectName,
			"service", serviceName,
			"error", err,
		)
	}

	dockerClient, err := s.dockerClient(ctx)
	if err != nil {
		return err
	}
	backupID, stopErr := s.stopAndRenameStandaloneContainer(ctx, dockerClient, target, inspect)
	if stopErr != nil {
		return stopErr
	}
	return s.createStartOrRollback(ctx, dockerClient, target, inspect, newRef, backupID)
}

// createStartOrRollback recreates the container as newRef, spelled like its configured image, and
// restores backupID, or recreates it from its old image ID without one, when that fails.
func (s *Service) createStartOrRollback(ctx context.Context, dockerClient *mobyClient.Client, cnt mobyContainer.Summary, inspect mobyContainer.InspectResponse, newRef, backupID string) error {
	// The old container is already stopped and renamed; a caller cancel must not strand it there.
	ctx, cancel := s.detachedCtx(ctx)
	defer cancel()
	newRef = refs.PreserveConfiguredRef(kit.FromPtr(inspect.Config).Image, newRef)
	name := containerSummaryName(cnt)
	createdID, err := s.createAndStartStandaloneContainer(ctx, dockerClient, cnt, inspect, newRef)
	if err == nil {
		if backupID == "" {
			return nil
		}
		removeCtx, cancelRemove := s.opCtx(ctx)
		_, removeErr := dockerClient.ContainerRemove(removeCtx, backupID, mobyClient.ContainerRemoveOptions{Force: true})
		cancelRemove()
		if removeErr != nil && !errdefs.IsNotFound(removeErr) {
			s.logger.WarnContext(ctx, "failed to remove backup container after update", "containerId", backupID, "containerName", name, "error", removeErr)
			return nil
		}
		_ = s.recordEvent(ctx, "container_delete", backupID, name, map[string]any{"action": "updater_delete"})
		return nil
	}
	s.removeFailedCreatedContainer(ctx, dockerClient, createdID, name)

	running := kit.FromPtr(inspect.State).Running || kit.FromPtr(inspect.State).Restarting
	if backupID != "" && (!running || !s.networkModeMissing(ctx, dockerClient, inspect)) {
		restoreCtx, cancelRestore := s.opCtx(ctx)
		defer cancelRestore()
		if _, renameErr := dockerClient.ContainerRename(restoreCtx, backupID, mobyClient.ContainerRenameOptions{NewName: strings.TrimPrefix(inspect.Name, "/")}); renameErr != nil {
			return fmt.Errorf("%w; rollback failed: rename backup: %w", err, renameErr)
		}
		if running {
			if _, startErr := dockerClient.ContainerStart(restoreCtx, backupID, mobyClient.ContainerStartOptions{}); startErr != nil {
				return fmt.Errorf("%w; rollback failed: start backup: %w", err, startErr)
			}
		}
		_ = s.recordEvent(ctx, "container_rollback", backupID, name, map[string]any{
			"action":         "updater_rollback",
			"oldContainerID": cnt.ID,
			"rollbackImage":  inspect.Image,
		})
		return fmt.Errorf("%w; rollback succeeded", err)
	}

	if strings.TrimSpace(inspect.Image) == "" {
		return fmt.Errorf("%w; rollback failed: %w", err, errors.New("old image ID unavailable"))
	}
	rollbackID, rollbackErr := s.createAndStartStandaloneContainer(ctx, dockerClient, cnt, inspect, inspect.Image)
	if rollbackErr != nil {
		s.removeFailedCreatedContainer(ctx, dockerClient, rollbackID, name)
		if backupID != "" {
			renameCtx, cancelRename := s.opCtx(ctx)
			defer cancelRename()
			if _, renameErr := dockerClient.ContainerRename(renameCtx, backupID, mobyClient.ContainerRenameOptions{NewName: strings.TrimPrefix(inspect.Name, "/")}); renameErr != nil {
				rollbackErr = fmt.Errorf("%w; rename backup: %w", rollbackErr, renameErr)
			}
		}
		return fmt.Errorf("%w; rollback failed: %w", err, rollbackErr)
	}
	s.removeFailedCreatedContainer(ctx, dockerClient, backupID, name)
	_ = s.recordEvent(ctx, "container_rollback", rollbackID, name, map[string]any{
		"action":         "updater_rollback",
		"oldContainerID": cnt.ID,
		"rollbackImage":  inspect.Image,
	})
	return fmt.Errorf("%w; rollback succeeded", err)
}

// Inspect assigns names even to anonymous volumes. Only an explicit source
// proves Docker will retain the volume when an auto-remove container stops.
func hasAnonymousVolume(inspect mobyContainer.InspectResponse) bool {
	return slices.ContainsFunc(inspect.Mounts, func(mp mobyContainer.MountPoint) bool {
		if mp.Type != mobyMount.TypeVolume {
			return false
		}
		for _, m := range inspect.HostConfig.Mounts {
			if m.Type == mobyMount.TypeVolume && m.Source != "" && path.Clean(m.Target) == path.Clean(mp.Destination) {
				return false
			}
		}
		for _, bind := range inspect.HostConfig.Binds {
			source, rest, ok := strings.Cut(bind, ":")
			target, _, _ := strings.Cut(rest, ":")
			if ok && source != "" && path.Clean(target) == path.Clean(mp.Destination) {
				return false
			}
		}
		return true
	})
}

func (s *Service) networkModeMissing(ctx context.Context, dockerClient *mobyClient.Client, inspect mobyContainer.InspectResponse) bool {
	mode := kit.FromPtr(inspect.HostConfig).NetworkMode
	if _, attached := kit.FromPtr(inspect.NetworkSettings).Networks[string(mode)]; attached || !mode.IsUserDefined() {
		return false
	}
	opCtx, cancel := s.opCtx(ctx)
	defer cancel()
	if _, err := dockerClient.NetworkInspect(opCtx, string(mode), mobyClient.NetworkInspectOptions{}); !errdefs.IsNotFound(err) {
		return false
	}
	version, err := dockerClient.ServerVersion(opCtx, mobyClient.ServerVersionOptions{})
	return err == nil && compat.DetectEngineCompatibility(version, mobySystem.Info{}).Name != "podman"
}

func (s *Service) stopAndRenameStandaloneContainer(ctx context.Context, dockerClient *mobyClient.Client, cnt mobyContainer.Summary, inspect mobyContainer.InspectResponse) (string, error) {
	if kit.FromPtr(inspect.HostConfig).AutoRemove && hasAnonymousVolume(inspect) {
		return "", errors.New("refusing to stop auto-remove container with an anonymous volume")
	}
	if len(kit.FromPtr(inspect.NetworkSettings).Networks) == 0 && s.networkModeMissing(ctx, dockerClient, inspect) {
		return "", fmt.Errorf("refusing to stop container without networks: its network %s no longer exists", inspect.HostConfig.NetworkMode)
	}
	name := containerSummaryName(cnt)
	stopCtx, cancelStop := s.opCtx(ctx)
	_, err := dockerClient.ContainerStop(stopCtx, cnt.ID, mobyClient.ContainerStopOptions{Signal: s.config.LabelPolicy.StopSignal(labelsFromInspect(inspect))})
	cancelStop()
	if err != nil {
		return "", fmt.Errorf("stop: %w", err)
	}
	_ = s.recordEvent(ctx, "container_stop", cnt.ID, name, map[string]any{"action": "updater_stop"})

	// The container is already stopped; finish wait/rename or restore it even if the caller canceled.
	detached, cancelDetached := s.detachedCtx(ctx)
	defer cancelDetached()
	opCtx, cancelOp := s.opCtx(detached)
	defer cancelOp()
	if kit.FromPtr(inspect.HostConfig).AutoRemove {
		// The daemon removes --rm containers once stopped; wait so the name is free for the recreate.
		wait := dockerClient.ContainerWait(opCtx, cnt.ID, mobyClient.ContainerWaitOptions{Condition: mobyContainer.WaitConditionRemoved})
		select {
		case <-wait.Result:
		case err = <-wait.Error:
		}
		if err != nil && !errdefs.IsNotFound(err) {
			return "", fmt.Errorf("remove: %w", err)
		}
		_ = s.recordEvent(detached, "container_delete", cnt.ID, name, map[string]any{"action": "updater_delete"})
		return "", nil
	}
	if _, err = dockerClient.ContainerRename(opCtx, cnt.ID, mobyClient.ContainerRenameOptions{
		NewName: fmt.Sprintf("%s-arcane-update-%d", strings.TrimPrefix(inspect.Name, "/"), time.Now().UnixNano()),
	}); err != nil {
		if kit.FromPtr(inspect.State).Running || kit.FromPtr(inspect.State).Restarting {
			startCtx, cancelStart := s.opCtx(detached)
			_, startErr := dockerClient.ContainerStart(startCtx, cnt.ID, mobyClient.ContainerStartOptions{})
			cancelStart()
			if startErr != nil {
				return "", fmt.Errorf("rename: %w; rollback failed: start container: %w", err, startErr)
			}
			return "", fmt.Errorf("rename: %w; rollback succeeded", err)
		}
		return "", fmt.Errorf("rename: %w", err)
	}
	return cnt.ID, nil
}

// createAndStartStandaloneContainer recreates inspect's container from imageRef, starting it only if the old one ran.
func (s *Service) createAndStartStandaloneContainer(
	ctx context.Context, dockerClient *mobyClient.Client, cnt mobyContainer.Summary, inspect mobyContainer.InspectResponse, imageRef string,
) (string, error) {
	name := containerSummaryName(cnt)
	oldImageCtx, cancelOldImage := s.opCtx(ctx)
	oldImage, err := dockerClient.ImageInspect(oldImageCtx, inspect.Image)
	cancelOldImage()
	if err != nil {
		s.logger.WarnContext(ctx, "could not inspect previous image; keeping its inherited container config", "image", inspect.Image, "error", err)
	}
	prepCtx, cancelPrep := s.opCtx(ctx)
	hostConfig, _, _, err := compat.PrepareRecreateHostConfigForEngine(prepCtx, dockerClient, inspect.ID, inspect.HostConfig)
	cancelPrep()
	if err != nil {
		return "", fmt.Errorf("prepare host config: %w", err)
	}
	networkMode := kit.FromPtr(hostConfig).NetworkMode
	if hostConfig != nil {
		if s.networkModeMissing(ctx, dockerClient, inspect) {
			hostConfig.NetworkMode = ""
		}
		// keep: hostConfig is the compat package's prepared copy; a full HostConfig literal reads worse
		hostConfig.Binds, hostConfig.Mounts = pinVolumeMounts(hostConfig.Binds, hostConfig.Mounts, inspect.Mounts)
	}
	if networkMode.IsContainer() {
		// keep: hostConfig is the compat package's prepared copy; a full HostConfig literal reads worse
		hostConfig.PortBindings, hostConfig.PublishAllPorts = nil, false
	}

	// Drop what the container inherited from its old image so the daemon merges in the new image's
	// defaults, as on a fresh create; an unknown old image strips nothing.
	imageConfig := cmp.Or(oldImage.Config, &v1.DockerOCIImageConfig{})
	portBindings := kit.FromPtr(inspect.HostConfig).PortBindings
	// keep: by-value copy of the inspected config; a full 25-field container.Config literal reads worse
	cfg := new(kit.FromPtr(inspect.Config))
	configuredRef := strings.TrimSpace(kit.Ternary(refs.IsImageIDLikeReference(cfg.Image), cfg.Labels[labels.LabelConfiguredImage], cfg.Image))
	cfg.Image = imageRef
	cfg.Hostname = kit.Ternary(cfg.Hostname == inspect.ID[:min(12, len(inspect.ID))] || networkMode.IsHost() || networkMode.IsContainer(), "", cfg.Hostname)
	cfg.Domainname = kit.Ternary(networkMode.IsHost() || networkMode.IsContainer(), "", cfg.Domainname)
	cfg.Env = slices.DeleteFunc(slices.Clone(cfg.Env), func(env string) bool { return slices.Contains(imageConfig.Env, env) })
	cfg.Labels = maps.Clone(cfg.Labels)
	maps.DeleteFunc(cfg.Labels, func(key, value string) bool {
		imageValue, ok := imageConfig.Labels[key]
		return key == labels.LabelConfiguredImage || (ok && imageValue == value)
	})
	if refs.IsImageIDLikeReference(imageRef) && configuredRef != "" && !refs.IsImageIDLikeReference(configuredRef) {
		cfg.Labels = kit.Ternary(cfg.Labels == nil, map[string]string{}, cfg.Labels)
		cfg.Labels[labels.LabelConfiguredImage] = configuredRef
	}
	cfg.Volumes = maps.Clone(cfg.Volumes)
	maps.DeleteFunc(cfg.Volumes, func(target string, _ struct{}) bool {
		_, ok := imageConfig.Volumes[target]
		return ok
	})
	cfg.ExposedPorts = kit.Ternary(networkMode.IsContainer(), nil, maps.Clone(cfg.ExposedPorts))
	maps.DeleteFunc(cfg.ExposedPorts, func(port mobyNetwork.Port, _ struct{}) bool {
		_, exposed := imageConfig.ExposedPorts[port.String()]
		_, bound := portBindings[port]
		return exposed && !bound
	})
	cfg.Entrypoint, cfg.Cmd = slices.Clone(cfg.Entrypoint), slices.Clone(cfg.Cmd)
	// The daemon only inherits the image's Cmd when Entrypoint is inherited too.
	if slices.Equal(cfg.Entrypoint, imageConfig.Entrypoint) {
		cfg.Entrypoint = nil
		if slices.Equal(cfg.Cmd, imageConfig.Cmd) {
			cfg.Cmd, cfg.ArgsEscaped = nil, false
		}
	}
	cfg.WorkingDir = kit.Ternary(cfg.WorkingDir == imageConfig.WorkingDir, "", cfg.WorkingDir)
	cfg.User = kit.Ternary(cfg.User == imageConfig.User, "", cfg.User)
	cfg.StopSignal = kit.Ternary(cfg.StopSignal == imageConfig.StopSignal, "", cfg.StopSignal)
	cfg.Shell = kit.Ternary(slices.Equal(cfg.Shell, imageConfig.Shell), nil, cfg.Shell)
	cfg.OnBuild = kit.Ternary(slices.Equal(cfg.OnBuild, imageConfig.OnBuild), nil, cfg.OnBuild)
	if cfg.Healthcheck != nil && imageConfig.Healthcheck != nil {
		cfg.Healthcheck = new(mobyContainer.HealthConfig{
			Test:          kit.Ternary(slices.Equal(cfg.Healthcheck.Test, imageConfig.Healthcheck.Test), nil, cfg.Healthcheck.Test),
			Interval:      kit.Ternary(cfg.Healthcheck.Interval == imageConfig.Healthcheck.Interval, 0, cfg.Healthcheck.Interval),
			Timeout:       kit.Ternary(cfg.Healthcheck.Timeout == imageConfig.Healthcheck.Timeout, 0, cfg.Healthcheck.Timeout),
			StartPeriod:   kit.Ternary(cfg.Healthcheck.StartPeriod == imageConfig.Healthcheck.StartPeriod, 0, cfg.Healthcheck.StartPeriod),
			StartInterval: kit.Ternary(cfg.Healthcheck.StartInterval == imageConfig.Healthcheck.StartInterval, 0, cfg.Healthcheck.StartInterval),
			Retries:       kit.Ternary(cfg.Healthcheck.Retries == imageConfig.Healthcheck.Retries, 0, cfg.Healthcheck.Retries),
		})
	}

	newImageCtx, cancelNewImage := s.opCtx(ctx)
	apiVersion := compat.DetectDockerAPIVersion(newImageCtx, dockerClient)
	var inspectOptions []mobyClient.ImageInspectOption
	if compat.IsDockerAPIVersionAtLeast(apiVersion, "1.48") {
		inspectOptions = append(inspectOptions, mobyClient.ImageInspectWithManifests(true))
	}
	newImage, err := dockerClient.ImageInspect(newImageCtx, imageRef, inspectOptions...)
	cancelNewImage()
	if err != nil {
		s.logger.WarnContext(ctx, "could not inspect target image; keeping its Compose image label", "image", imageRef, "error", err)
	}
	if _, ok := cfg.Labels[compose.ImageLabelKey]; ok && err == nil {
		// Mirror Compose: the host platform's available image manifest, else the only available one, else the image ID.
		available := slices.DeleteFunc(slices.Clone(newImage.Manifests), func(m mobyImage.ManifestSummary) bool { return m.Kind != mobyImage.ManifestKindImage || !m.Available })
		matcher := platforms.Default()
		i := slices.IndexFunc(available, func(m mobyImage.ManifestSummary) bool {
			return m.ImageData != nil && matcher.Match(m.ImageData.Platform)
		})
		if i < 0 && len(available) == 1 {
			i = 0
		}
		cfg.Labels[compose.ImageLabelKey] = newImage.ID
		if i >= 0 {
			cfg.Labels[compose.ImageLabelKey] = available[i].ID
		}
	}

	networkingConfig := func() *mobyNetwork.NetworkingConfig {
		if networkMode.IsContainer() {
			return nil
		}
		shortID := inspect.ID[:min(12, len(inspect.ID))]
		networks := kit.FromPtr(inspect.NetworkSettings).Networks
		endpoints := make(map[string]*mobyNetwork.EndpointSettings, len(networks))
		for networkName, endpoint := range networks {
			endpoint = cmp.Or(endpoint, &mobyNetwork.EndpointSettings{})
			// Pre-1.44 inspect lists the old short ID as an alias; carrying it over would accumulate them.
			endpoints[networkName] = &mobyNetwork.EndpointSettings{
				IPAMConfig: endpoint.IPAMConfig,
				Links:      endpoint.Links,
				Aliases:    slices.DeleteFunc(slices.Clone(endpoint.Aliases), func(alias string) bool { return alias == shortID }),
				DriverOpts: endpoint.DriverOpts,
				GwPriority: endpoint.GwPriority,
				MacAddress: endpoint.MacAddress,
			}
		}
		if sanitized := compat.SanitizeContainerCreateEndpointSettingsForDockerAPI(endpoints, apiVersion); len(sanitized) > 0 {
			return &mobyNetwork.NetworkingConfig{EndpointsConfig: sanitized}
		}
		return nil
	}()

	createCtx, cancelCreate := s.opCtx(ctx)
	resp, err := compat.ContainerCreateWithCompatibility(createCtx, dockerClient, compat.CreateRequest{
		Options: mobyClient.ContainerCreateOptions{
			Config:           cfg,
			HostConfig:       hostConfig,
			NetworkingConfig: networkingConfig,
			Name:             strings.TrimPrefix(inspect.Name, "/"),
		},
		APIVersion: apiVersion,
	})
	cancelCreate()
	if err != nil {
		return resp.ID, fmt.Errorf("create: %w", err)
	}
	_ = s.recordEvent(ctx, "container_create", resp.ID, name, map[string]any{"action": "updater_create", "newImageID": newImage.ID})

	if kit.FromPtr(inspect.State).Running || kit.FromPtr(inspect.State).Restarting {
		startCtx, cancelStart := s.opCtx(ctx)
		_, err = dockerClient.ContainerStart(startCtx, resp.ID, mobyClient.ContainerStartOptions{})
		cancelStart()
		if err != nil {
			inspectCtx, cancelInspect := s.opCtx(ctx)
			inspected, inspectErr := compat.ContainerInspectWithCompatibility(inspectCtx, dockerClient, resp.ID, mobyClient.ContainerInspectOptions{})
			cancelInspect()
			switch {
			case inspectErr != nil:
				return resp.ID, fmt.Errorf("start: %w; inspect after start error: %w", err, inspectErr)
			case !kit.FromPtr(inspected.Container.State).Running:
				return resp.ID, fmt.Errorf("start: %w", err)
			}
			s.logger.WarnContext(ctx, "container start returned error but inspect reports running", "containerId", resp.ID, "containerName", name, "error", err)
		}
		_ = s.recordEvent(ctx, "container_start", resp.ID, name, map[string]any{"action": "updater_start"})
	}
	_ = s.recordEvent(ctx, "container_update", resp.ID, name, map[string]any{"oldContainerID": cnt.ID, "newContainerID": resp.ID, "newImage": imageRef})
	return resp.ID, nil
}

// pinVolumeMounts reattaches every volume the old container mounted by name, so anonymous and
// image-declared volumes keep their data instead of being recreated empty.
func pinVolumeMounts(binds []string, mounts []mobyMount.Mount, mountPoints []mobyContainer.MountPoint) ([]string, []mobyMount.Mount) {
	binds, mounts = slices.Clone(binds), slices.Clone(mounts)
	for _, mountPoint := range mountPoints {
		if mountPoint.Type != mobyMount.TypeVolume || mountPoint.Name == "" {
			continue
		}
		destination := path.Clean(mountPoint.Destination)
		if i := slices.IndexFunc(mounts, func(m mobyMount.Mount) bool { return path.Clean(m.Target) == destination }); i >= 0 {
			if mounts[i].Type == mobyMount.TypeVolume && mounts[i].Source == "" {
				// keep: fills the cloned mount's empty source; a mount.Mount literal would drop its options
				mounts[i].Source = mountPoint.Name
			}
			continue
		}
		// Short syntax is "/dest" for an anonymous volume, else "source:/dest[:options]".
		i := slices.IndexFunc(binds, func(bind string) bool {
			parts := strings.SplitN(bind, ":", 3)
			return path.Clean(parts[min(1, len(parts)-1)]) == destination
		})
		switch {
		case i < 0:
			mounts = append(mounts, mobyMount.Mount{
				Type:     mobyMount.TypeVolume,
				Source:   mountPoint.Name,
				Target:   mountPoint.Destination,
				ReadOnly: !mountPoint.RW,
			})
		case !strings.Contains(binds[i], ":"):
			binds[i] = mountPoint.Name + ":" + binds[i]
		}
	}
	return binds, mounts
}

func (s *Service) removeFailedCreatedContainer(ctx context.Context, dockerClient *mobyClient.Client, containerID, containerName string) {
	if containerID == "" {
		return
	}
	removeCtx, cancelRemove := s.opCtx(ctx)
	_, err := dockerClient.ContainerRemove(removeCtx, containerID, mobyClient.ContainerRemoveOptions{Force: true})
	cancelRemove()
	if err != nil {
		s.logger.WarnContext(ctx, "failed to remove container after unsuccessful recreate", "containerId", containerID, "containerName", containerName, "error", err)
		return
	}
	_ = s.recordEvent(ctx, "container_cleanup", containerID, containerName, map[string]any{"action": "updater_cleanup_failed_create"})
}

// pinNetworkContainer rewrites a container:<id> network mode to the owner's name, which survives its recreate.
func pinNetworkContainer(inspect *mobyContainer.InspectResponse, containers []mobyContainer.Summary) {
	if !kit.FromPtr(inspect.HostConfig).NetworkMode.IsContainer() {
		return
	}
	ref := strings.TrimPrefix(strings.TrimSpace(inspect.HostConfig.NetworkMode.ConnectedContainer()), "/")
	if ref == "" || slices.ContainsFunc(containers, func(c mobyContainer.Summary) bool { return containerSummaryName(c) == ref }) {
		return
	}
	if i := slices.IndexFunc(containers, func(c mobyContainer.Summary) bool { return strings.HasPrefix(c.ID, ref) }); i >= 0 {
		// keep: HostConfig is the inspected container's own; a full HostConfig literal reads worse
		inspect.HostConfig.NetworkMode = mobyContainer.NetworkMode("container:" + containerSummaryName(containers[i]))
	}
}

// containerSummaryName returns the container's own name, skipping legacy link aliases such as
// "web/db", or its short ID when it has none.
func containerSummaryName(cnt mobyContainer.Summary) string {
	if i := slices.IndexFunc(cnt.Names, func(n string) bool { return !strings.Contains(strings.TrimPrefix(n, "/"), "/") }); i >= 0 {
		return cmp.Or(strings.TrimPrefix(cnt.Names[i], "/"), cnt.ID[:min(12, len(cnt.ID))])
	}
	return cnt.ID[:min(12, len(cnt.ID))]
}
