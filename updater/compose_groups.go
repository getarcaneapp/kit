package updater

import (
	"context"
	"fmt"
	"slices"

	"kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/internal/deps"
	"kit.getarcane.app/updater/types"
)

type (
	composeGroup struct {
		err         error
		images      map[string]types.ServiceImageChange
		projectName string
		services    []string
		tagChanges  bool
	}

	composeProjectLookup struct {
		err     error
		project ComposeProject
	}

	composeProjectCache map[string]composeProjectLookup
)

func (s *Service) lookupComposeProject(ctx context.Context, cache composeProjectCache, projectName string) (ComposeProject, error) {
	if cached, ok := cache[projectName]; ok {
		return cached.project, cached.err
	}
	opCtx, cancel := s.opCtx(ctx)
	project, err := s.config.ProjectUpdater.ProjectByComposeName(opCtx, projectName)
	cancel()
	if cache != nil {
		cache[projectName] = composeProjectLookup{project: project, err: err}
	}
	return project, err
}

// buildComposeGroups groups planned Compose containers by resolved project, flagging conflicting service targets.
func (s *Service) buildComposeGroups(ctx context.Context, sorted []deps.ContainerWithDeps, plansByName map[string]*restartPlan, cache composeProjectCache) map[string]composeGroup {
	if cache == nil {
		cache = composeProjectCache{}
	}
	groups := map[string]composeGroup{}
	for _, candidate := range sorted {
		plan := kit.FromPtr(plansByName[candidate.Name])
		labels := kit.FromPtr(kit.FromPtr(plan.inspect).Config).Labels
		projectName, serviceName := docker.ComposeProjectLabel(labels), docker.ComposeServiceLabel(labels)
		if plan.newRef == "" || kit.FromPtr(plan.inspect).Config == nil || s.isSelfUpdateCandidate(plan.cnt.ID, labels) || projectName == "" || serviceName == "" {
			continue
		}
		project, err := s.lookupComposeProject(ctx, cache, projectName)
		if err != nil || project.ID == "" {
			continue
		}
		group := groups[project.ID]
		change := types.ServiceImageChange{ExpectedRef: plan.inspect.Config.Image, TargetRef: plan.newRef}
		previous, seen := group.images[serviceName]
		images := kit.Ternary(group.images == nil, map[string]types.ServiceImageChange{}, group.images)
		images[serviceName] = change
		groups[project.ID] = composeGroup{
			images:      images,
			tagChanges:  group.tagChanges || isComposeTagChange(plan.inspect, plan.newRef),
			err:         kit.Ternary(seen && previous != change, fmt.Errorf("conflicting targets for compose service %s/%s", projectName, serviceName), group.err),
			projectName: projectName,
			services:    slices.Concat(group.services, kit.Ternary(seen, nil, []string{serviceName})),
		}
	}
	return groups
}
