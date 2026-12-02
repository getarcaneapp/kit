package deps

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"

	"kit.getarcane.app"
	"kit.getarcane.app/updater/labels"
)

type (
	// ContainerWithDeps represents a container and its restart dependencies.
	ContainerWithDeps struct {
		Container   container.Summary
		Name        string
		Links       []string
		DependsOn   []string
		NetworkDeps []string
	}

	// ContainerSorter topologically sorts containers by dependency.
	ContainerSorter struct {
		containers  []ContainerWithDeps
		nameToIndex map[string]int
		visited     map[string]bool
		marked      map[string]bool
		sorted      []ContainerWithDeps
	}
)

// NewContainerSorter creates a sorter for containers.
func NewContainerSorter(containers []ContainerWithDeps) *ContainerSorter {
	nameToIndex := make(map[string]int, len(containers))
	for i, c := range containers {
		nameToIndex[c.Name] = i
	}
	return &ContainerSorter{
		containers:  containers,
		nameToIndex: nameToIndex,
		visited:     make(map[string]bool),
		marked:      make(map[string]bool),
		sorted:      make([]ContainerWithDeps, 0, len(containers)),
	}
}

// Sort returns containers in dependency order.
func (s *ContainerSorter) Sort() ([]ContainerWithDeps, error) {
	for _, c := range s.containers {
		if !s.visited[c.Name] {
			if err := s.visit(c, nil); err != nil {
				return nil, err
			}
		}
	}
	return s.sorted, nil
}

// ExtractContainerDeps extracts dependency information from a container
// inspect response, keyed by the caller's display name for the container.
func ExtractContainerDeps(ctx context.Context, logger *slog.Logger, name string, cnt container.Summary, inspect container.InspectResponse) ContainerWithDeps {
	var links []string
	for _, link := range kit.FromPtr(inspect.HostConfig).Links {
		linkName, _, _ := strings.Cut(link, ":")
		links = append(links, strings.TrimPrefix(linkName, "/"))
	}
	deps, hasDeps := labels.Lookup(kit.FromPtr(inspect.Config).Labels, labels.LabelDependsOn)
	var dependsOn []string
	if hasDeps {
		for _, dep := range kit.TrimNonEmpty(strings.Split(deps, ",")) {
			if trimmed := strings.TrimPrefix(dep, "/"); trimmed != "" {
				dependsOn = append(dependsOn, trimmed)
			}
		}
	}
	var networkDeps []string
	if kit.FromPtr(inspect.HostConfig).NetworkMode.IsContainer() {
		if target := strings.TrimPrefix(strings.TrimSpace(kit.FromPtr(inspect.HostConfig).NetworkMode.ConnectedContainer()), "/"); target != "" {
			networkDeps = []string{target}
		}
	}
	c := ContainerWithDeps{
		Container:   cnt,
		Name:        name,
		Links:       links,
		DependsOn:   dependsOn,
		NetworkDeps: networkDeps,
	}

	cmp.Or(logger, slog.Default()).DebugContext(ctx, "ExtractContainerDeps: extracted dependencies", "container", c.Name, "links", c.Links, "dependsOn", c.DependsOn, "networkDeps", c.NetworkDeps)
	return c
}

// UpdateImplicitRestart marks every container depending on a marked one and
// returns the newly marked names; repeat until it returns none.
func UpdateImplicitRestart(containers []ContainerWithDeps, markedForRestart map[string]bool) []string {
	var implicitRestarts []string
	for _, c := range containers {
		if markedForRestart[c.Name] {
			continue
		}
		if !slices.ContainsFunc(slices.Concat(c.Links, c.DependsOn, c.NetworkDeps), func(dep string) bool {
			return markedForRestart[dep]
		}) {
			continue
		}
		markedForRestart[c.Name] = true
		implicitRestarts = append(implicitRestarts, c.Name)
	}
	return implicitRestarts
}

func (s *ContainerSorter) visit(c ContainerWithDeps, path []string) error {
	if s.marked[c.Name] {
		cycle := append(slices.Clone(path), c.Name)
		start := slices.Index(cycle, c.Name)
		if start >= 0 {
			cycle = cycle[start:]
		}
		return fmt.Errorf("circular dependency detected: %s", strings.Join(cycle, " -> "))
	}
	if s.visited[c.Name] {
		return nil
	}

	s.marked[c.Name] = true
	defer delete(s.marked, c.Name)
	path = append(path, c.Name)

	for _, depName := range kit.Unique(slices.Concat(c.Links, c.DependsOn, c.NetworkDeps)) {
		if idx, ok := s.nameToIndex[depName]; ok {
			if err := s.visit(s.containers[idx], path); err != nil {
				return err
			}
		}
	}

	s.visited[c.Name] = true
	s.sorted = append(s.sorted, c) // keep: sorter accumulates the order across recursive visits
	return nil
}
