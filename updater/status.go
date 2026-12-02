package updater

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Status returns a point-in-time updater status snapshot.
func (s *Service) Status() Status {
	s.statusMu.Lock()
	containerIDs := append([]string{}, slices.Sorted(maps.Keys(s.updatingContainers))...)
	projectIDs := append([]string{}, slices.Sorted(maps.Keys(s.updatingProjects))...)
	s.statusMu.Unlock()
	return Status{
		UpdatingContainers: len(containerIDs),
		UpdatingProjects:   len(projectIDs),
		ContainerIDs:       containerIDs,
		ProjectIDs:         projectIDs,
	}
}

// BeginContainerUpdate claims a container for updating and returns an idempotent callback that releases it. It
// returns ErrUpdateInProgress, with a no-op callback, while another update holds the same container.
func (s *Service) BeginContainerUpdate(containerID string) (func(), error) {
	containerID = strings.TrimSpace(containerID)
	if containerID == "" {
		return func() {}, nil
	}
	s.statusMu.Lock()
	if _, active := s.updatingContainers[containerID]; active {
		s.statusMu.Unlock()
		return func() {}, fmt.Errorf("%w: %s", ErrUpdateInProgress, containerID)
	}
	s.updatingContainers[containerID] = struct{}{}
	s.statusMu.Unlock()
	return sync.OnceFunc(func() {
		s.statusMu.Lock()
		delete(s.updatingContainers, containerID)
		s.statusMu.Unlock()
	}), nil
}

// BeginProjectUpdate marks a project as updating and returns an idempotent completion callback.
func (s *Service) BeginProjectUpdate(projectID string) func() {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return func() {}
	}
	s.statusMu.Lock()
	s.updatingProjects[projectID]++
	s.statusMu.Unlock()
	return sync.OnceFunc(func() {
		s.statusMu.Lock()
		if count := s.updatingProjects[projectID]; count <= 1 {
			delete(s.updatingProjects, projectID)
		} else {
			s.updatingProjects[projectID] = count - 1
		}
		s.statusMu.Unlock()
	})
}
