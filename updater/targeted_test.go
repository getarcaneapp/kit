package updater

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"

	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/internal/deps"
	"kit.getarcane.app/updater/labels"
	updatetypes "kit.getarcane.app/updater/types"
)

type (
	targetedDocker struct {
		created    map[string]string
		inspects   map[string]int
		containers []container.InspectResponse
		mutations  int
		mu         sync.Mutex
	}

	countingSettings struct {
		calls int
	}

	targetedComposeAdapter struct {
		fixture *targetedDocker
		changes map[string]updatetypes.ServiceImageChange
		fakeProjectUpdater
		calls int
		fail  bool
	}

	selectiveTargetPuller struct{ failedRef string }

	cancelOnNotify struct {
		cancel context.CancelFunc
		once   sync.Once
	}

	failOnceClearStore struct {
		PendingStore
		failContainerID string
	}
)

func newTargetedContainer(id, constraint string) container.InspectResponse {
	return container.InspectResponse{
		ID: id, Name: "/" + id, Image: "sha256:shared", State: &container.State{Running: true},
		Config: &container.Config{Image: "app:1.0.0", Labels: map[string]string{labels.LabelUpdateStrategy: "tag", labels.LabelUpdateConstraint: constraint}},
	}
}

func targetedPending(id, target string) ImageUpdateRecord {
	return ImageUpdateRecord{ID: "sha256:shared", ContainerID: id, Repository: "app", Tag: "1.0.0", LatestVersion: &target, HasUpdate: true, UpdateType: UpdateTypeTag}
}

func (f *targetedDocker) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/containers/json":
			var summaries []container.Summary
			for _, cnt := range f.containers {
				filter := r.URL.Query().Get("filters")
				service := cnt.Config.Labels[docker.ComposeServiceLabelKey]
				if filter != "" && (service == "" || !strings.Contains(filter, docker.ComposeServiceLabelKey+"="+service)) {
					continue
				}
				state := container.StateExited
				if cnt.State != nil && cnt.State.Running {
					state = container.StateRunning
				}
				summaries = append(summaries, container.Summary{ID: cnt.ID, Names: []string{cnt.Name}, Image: cnt.Config.Image, ImageID: cnt.Image, Labels: cnt.Config.Labels, State: state})
			}
			writeDockerJSON(t, w, summaries)
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/containers/") && strings.HasSuffix(path, "/json"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/json")
			if f.inspects != nil {
				f.inspects[id]++
			}
			for _, cnt := range f.containers {
				if cnt.ID == id {
					writeDockerJSON(t, w, cnt)
					return
				}
			}
			http.NotFound(w, r)
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/images/"):
			// Every target is already cached and has the exact same image ID as the old tag.
			writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:shared"})
		case r.Method == http.MethodPost && path == "/containers/create":
			var config container.Config
			if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
				t.Error(err)
				http.Error(w, "decode", 400)
				return
			}
			f.mutations++
			f.created[r.URL.Query().Get("name")] = config.Image
			writeDockerJSON(t, w, map[string]any{"Id": "created-" + r.URL.Query().Get("name")})
		case r.Method == http.MethodPost || r.Method == http.MethodDelete:
			f.mutations++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, path)
			http.NotFound(w, r)
		}
	}
}

func TestApplyPendingTargetedSharedImage(t *testing.T) {
	for _, tt := range []struct {
		name, secondTarget, secondConstraint string
		wantPulls                            int
		dryRun                               bool
	}{
		{name: "separate version ranges", secondTarget: "2.1.0", secondConstraint: "2.x", wantPulls: 2},
		{name: "deduplicate shared target", secondTarget: "1.2.0", secondConstraint: "1.x", wantPulls: 1},
		{name: "dry run", secondTarget: "2.1.0", secondConstraint: "2.x", dryRun: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fixture := &targetedDocker{
				containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", tt.secondConstraint)},
				created:    map[string]string{},
			}
			fixture.containers[1].Config.Image = "docker.io/library/app:1.0.0"
			dockerClient := newDockerClientForHandler(t, fixture.handler(t))
			store := NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", tt.secondTarget))
			puller := &fakePuller{}
			service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: puller})
			result, err := service.ApplyPending(t.Context(), Options{DryRun: tt.dryRun})
			if err != nil || result.Failed != 0 {
				t.Fatalf("ApplyPending = %#v, %v", result, err)
			}
			if len(puller.pulled) != tt.wantPulls {
				t.Fatalf("pulls = %#v", puller.pulled)
			}
			pending, err := store.PendingImageUpdates(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			if tt.dryRun {
				if fixture.mutations != 0 || len(pending) != 2 || len(result.Items) != 2 {
					t.Fatalf("dryrun mutated state or lost records: mutations %d pending %d result %#v", fixture.mutations, len(pending), result)
				}
				return
			}
			if len(pending) != 0 || len(fixture.created) != 2 || fixture.created["one"] != "app:1.2.0" || fixture.created["two"] != "docker.io/library/app:"+tt.secondTarget {
				t.Fatalf("pending=%d created=%#v result=%#v", len(pending), fixture.created, result)
			}
		})
	}
}

func (s *countingSettings) ExcludedContainers(context.Context) ([]string, error) {
	s.calls++
	return nil, nil
}

func TestApplyPendingTargetedInspectsEachContainerOnce(t *testing.T) {
	other := newTargetedContainer("other", "1.x")
	other.Config.Image, other.Image = "other:1", "sha256:other"
	fixture := &targetedDocker{
		containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "1.x"), other},
		created:    map[string]string{},
		inspects:   map[string]int{},
	}
	settings := &countingSettings{}
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("", "1.2.0")),
		ImagePuller:          &fakePuller{},
		Settings:             settings,
	})

	if result, err := service.ApplyPending(t.Context(), Options{}); err != nil || result.Failed != 0 {
		t.Fatalf("ApplyPending = %#v, %v", result, err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.inspects["other"] != 1 {
		t.Fatalf("unrelated container inspected %d times, want once as an implicit candidate", fixture.inspects["other"])
	}
	for id, calls := range fixture.inspects {
		if calls > 1 {
			t.Fatalf("container %s inspected %d times, want at most once; all=%v", id, calls, fixture.inspects)
		}
	}
	if settings.calls != 1 {
		t.Fatalf("ExcludedContainers calls = %d, want 1", settings.calls)
	}
}

func TestApplyPendingTargetedRetainsRejected(t *testing.T) {
	for _, tt := range []struct {
		change    func(*container.InspectResponse)
		name      string
		wantPulls int
		pullError bool
		skipped   bool
	}{
		{name: "disabled", skipped: true, change: func(c *container.InspectResponse) { c.Config.Labels[labels.LabelUpdater] = "false" }},
		{name: "digest pin", change: func(c *container.InspectResponse) { c.Config.Image = "app@sha256:" + strings.Repeat("a", 64) }},
		{name: "image ID", change: func(c *container.InspectResponse) { c.Config.Image = "sha256:" + strings.Repeat("a", 64) }},
		{name: "changed reference", change: func(c *container.InspectResponse) { c.Config.Image = "app:1.1.0" }},
		{name: "changed constraint", change: func(c *container.InspectResponse) { c.Config.Labels[labels.LabelUpdateConstraint] = "<1.1.0" }},
		{name: "changed strategy", change: func(c *container.InspectResponse) { c.Config.Labels[labels.LabelUpdateStrategy] = "digest" }},
		{name: "unsupported compose", change: func(c *container.InspectResponse) {
			c.Config.Labels[docker.ComposeProjectLabelKey] = "app"
			c.Config.Labels[docker.ComposeServiceLabelKey] = "web"
		}},
		{name: "pull failure", pullError: true, wantPulls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cnt := newTargetedContainer("one", "1.x")
			if tt.change != nil {
				tt.change(&cnt)
			}
			fixture := &targetedDocker{containers: []container.InspectResponse{cnt}, created: map[string]string{}}
			dockerClient := newDockerClientForHandler(t, fixture.handler(t))
			store := NewMemoryPendingStore(targetedPending("one", "1.2.0"))
			puller := &fakePuller{}
			if tt.pullError {
				puller.err = errors.New("registry unavailable")
			}
			service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: puller})
			result, err := service.ApplyPending(t.Context(), Options{Force: true})
			if err != nil {
				t.Fatal(err)
			}
			pending, err := store.PendingImageUpdates(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			wantFailed, wantSkipped := 1, 0
			if tt.skipped {
				wantFailed, wantSkipped = 0, 1
			}
			if result.Failed != wantFailed || result.Skipped != wantSkipped || len(pending) != 1 || len(puller.pulled) != tt.wantPulls || fixture.mutations != 0 {
				t.Fatalf("result=%#v pending=%d pulls=%#v mutations=%d", result, len(pending), puller.pulled, fixture.mutations)
			}
		})
	}
}

func (f *targetedComposeAdapter) UpdateServiceImages(_ context.Context, projectID string, changes map[string]updatetypes.ServiceImageChange) error {
	f.calls++
	f.changes = changes
	if f.fail {
		return errors.New("persist failed")
	}
	f.fixture.mu.Lock()
	defer f.fixture.mu.Unlock()
	for i := range f.fixture.containers {
		cnt := &f.fixture.containers[i]
		if change, ok := changes[cnt.Config.Labels[docker.ComposeServiceLabelKey]]; ok {
			cnt.Config.Image = change.TargetRef
		}
	}
	return nil
}

func TestApplyPendingTargetedComposeGroups(t *testing.T) {
	for _, tt := range []struct {
		name           string
		conflict, fail bool
	}{
		{name: "group service changes"}, {name: "conflicting service targets", conflict: true}, {name: "adapter failure retained", fail: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fixture := &targetedDocker{containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "1.x")}, created: map[string]string{}}
			for i := range fixture.containers {
				fixture.containers[i].Config.Labels[docker.ComposeProjectLabelKey] = "app"
				fixture.containers[i].Config.Labels[docker.ComposeServiceLabelKey] = fixture.containers[i].ID
			}
			if tt.conflict {
				fixture.containers[1].Config.Labels[docker.ComposeServiceLabelKey] = "one"
			}
			dockerClient := newDockerClientForHandler(t, fixture.handler(t))
			adapter := &targetedComposeAdapter{fakeProjectUpdater: fakeProjectUpdater{projects: map[string]ComposeProject{"app": {ID: "project-app"}}}, fixture: fixture, fail: tt.fail}
			store := NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", "1.3.0"))
			puller := &fakePuller{}
			service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: puller, ProjectUpdater: adapter})
			result, err := service.ApplyPending(t.Context(), Options{})
			pending, storeErr := store.PendingImageUpdates(t.Context())
			if storeErr != nil {
				t.Fatal(storeErr)
			}
			if tt.conflict {
				if err == nil || len(puller.pulled) != 0 || adapter.calls != 0 || len(pending) != 2 {
					t.Fatalf("conflict not blocked: result=%#v err=%v pulls=%#v calls=%d pending=%d", result, err, puller.pulled, adapter.calls, len(pending))
				}
				return
			}
			if err != nil || adapter.calls != 1 || len(adapter.changes) != 2 {
				t.Fatalf("group dispatch result=%#v err=%v calls=%d changes=%#v", result, err, adapter.calls, adapter.changes)
			}
			if tt.fail {
				if len(pending) != 2 || result.Failed != 2 {
					t.Fatalf("failed records lost result=%#v pending=%d", result, len(pending))
				}
				return
			}
			if len(pending) != 0 || result.Updated != 2 || fixture.mutations != 0 {
				t.Fatalf("result=%#v pending=%d mutations=%d", result, len(pending), fixture.mutations)
			}
			if adapter.changes["one"].ExpectedRef != "app:1.0.0" || adapter.changes["one"].TargetRef != "docker.io/library/app:1.2.0" {
				t.Fatalf("wrong persistence changes %#v", adapter.changes)
			}
		})
	}
}

func TestApplyPendingTargetedScopedClearing(t *testing.T) {
	fixture := &targetedDocker{containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "<1.1.0")}, created: map[string]string{}}
	// One record is already applied. Its successful verification must not clear
	// the rejected record for a different container using the same image ID.
	fixture.containers[0].Config.Image = "app:1.2.0"
	dockerClient := newDockerClientForHandler(t, fixture.handler(t))
	store := NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", "1.2.0"), targetedPending("missing", "1.2.0"))
	puller := &fakePuller{}
	service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: puller})
	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingImageUpdates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 || result.Failed != 1 || result.Skipped != 2 || len(puller.pulled) != 1 {
		t.Fatalf("result=%#v pending=%#v pulls=%#v", result, pending, puller.pulled)
	}
	for _, record := range pending {
		if record.ContainerID == "one" {
			t.Fatal("verified record remains pending")
		}
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.mutations != 0 {
		t.Fatalf("already configured target recreated: mutations=%d", fixture.mutations)
	}
}

func (p selectiveTargetPuller) PullImage(_ context.Context, ref string, _ io.Writer) error {
	if ref == p.failedRef {
		return errors.New("target unavailable")
	}
	return nil
}

func TestApplyPendingTargetedFailedComposeDependencyRetained(t *testing.T) {
	fixture := &targetedDocker{containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "1.x")}, created: map[string]string{}}
	for i := range fixture.containers {
		fixture.containers[i].Config.Labels[docker.ComposeProjectLabelKey] = "app"
		fixture.containers[i].Config.Labels[docker.ComposeServiceLabelKey] = fixture.containers[i].ID
	}
	fixture.containers[1].Config.Labels[labels.LabelDependsOn] = "one"
	dockerClient := newDockerClientForHandler(t, fixture.handler(t))
	adapter := &targetedComposeAdapter{fakeProjectUpdater: fakeProjectUpdater{projects: map[string]ComposeProject{"app": {ID: "project-app"}}}, fixture: fixture}
	store := NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", "1.3.0"))
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          selectiveTargetPuller{failedRef: "docker.io/library/app:1.3.0"},
		ProjectUpdater:       adapter,
	})
	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingImageUpdates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ContainerID != "two" {
		t.Fatalf("failed update record cleared by dependency restart: pending=%#v results=%#v", pending, result)
	}
	if adapter.calls != 1 || adapter.changes["two"].TargetRef != "app:1.0.0" {
		t.Fatalf("dependency changed image: changes=%#v calls=%d", adapter.changes, adapter.calls)
	}
	var failed, restarted bool
	for _, item := range result.Items {
		if item.ResourceID == "two" {
			failed = failed || item.Status == StatusFailed
			restarted = restarted || item.Status == StatusRestarted
		}
	}
	if !failed || !restarted {
		t.Fatalf("missing independent failure/restart outcomes: %#v", result)
	}
}

// IgnoreSettingsExclusions lets a user-requested batch update a container its settings exclude.
func TestApplyPendingTargetedIgnoreSettingsExclusionsUpdatesExcluded(t *testing.T) {
	const name = "settings-excluded"
	fixture := &targetedDocker{containers: []container.InspectResponse{newTargetedContainer(name, "1.x")}, created: map[string]string{}}
	server := httptest.NewServer(fixture.handler(t))
	defer server.Close()
	dockerClient, err := client.New(client.WithHost("tcp://docker-proxy:2375"), client.WithAPIVersion("1.41"), client.WithDialContext(func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := dockerClient.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         NewMemoryPendingStore(targetedPending(name, "1.2.0")),
		ImagePuller:          &fakePuller{},
		Settings:             &fakeSettings{excluded: []string{name}},
	})
	result, err := service.ApplyPending(t.Context(), Options{Force: true, IgnoreSettingsExclusions: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Updated != 1 || result.Failed != 0 {
		t.Fatalf("excluded container not updated despite IgnoreSettingsExclusions: %#v", result)
	}
}

// A pending batch, even forced, leaves stopped containers and the Docker proxy alone despite
// IgnoreSettingsExclusions, and leaves a settings exclusion alone unless that option is set.
func TestApplyPendingTargetedExcludedContainers(t *testing.T) {
	for _, name := range []string{"stopped", "docker-proxy", "settings-excluded"} {
		t.Run(name, func(t *testing.T) {
			cnt := newTargetedContainer(name, "1.x")
			if name == "stopped" {
				cnt.State.Running = false
			}
			settings := &fakeSettings{}
			if name == "settings-excluded" {
				settings.excluded = []string{name}
			}
			fixture := &targetedDocker{containers: []container.InspectResponse{cnt}, created: map[string]string{}}
			server := httptest.NewServer(fixture.handler(t))
			defer server.Close()
			dockerClient, err := client.New(client.WithHost("tcp://docker-proxy:2375"), client.WithAPIVersion("1.41"), client.WithDialContext(func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
			}))
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if closeErr := dockerClient.Close(); closeErr != nil {
					t.Error(closeErr)
				}
			}()
			store := NewMemoryPendingStore(targetedPending(name, "1.2.0"))
			puller := &fakePuller{}
			service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: puller, Settings: settings})
			result, err := service.ApplyPending(t.Context(), Options{Force: true, IgnoreSettingsExclusions: name != "settings-excluded"})
			if err != nil {
				t.Fatal(err)
			}
			pending, err := store.PendingImageUpdates(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			if len(pending) != 1 || len(puller.pulled) != 0 || fixture.mutations != 0 || result.Updated != 0 || result.Failed != 0 {
				t.Fatalf("excluded container mutated: pending=%#v pulls=%#v mutations=%d result=%#v", pending, puller.pulled, fixture.mutations, result)
			}
		})
	}
}

func TestApplyPendingTargetedSatisfiedDependencyCleared(t *testing.T) {
	fixture := &targetedDocker{containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "1.x")}, created: map[string]string{}}
	fixture.containers[1].Config.Image = "app:1.3.0"
	fixture.containers[1].Config.Labels[labels.LabelDependsOn] = "one"
	dockerClient := newDockerClientForHandler(t, fixture.handler(t))
	store := NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", "1.3.0"))
	service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: &fakePuller{}})
	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingImageUpdates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var satisfied, restarted bool
	for _, item := range result.Items {
		if item.ResourceID == "two" {
			satisfied = satisfied || item.Status == StatusUpToDate
			restarted = restarted || item.Status == StatusRestarted
		}
	}
	if len(pending) != 0 || !satisfied || !restarted {
		t.Fatalf("pending=%+v result=%+v", pending, result)
	}
}

func TestApplyPendingAutomaticTagPolicy(t *testing.T) {
	for _, strategy := range []string{"", "auto", "digest"} {
		t.Run(strategy, func(t *testing.T) {
			cnt := newTargetedContainer("one", "")
			cnt.Config.Labels = map[string]string{}
			if strategy != "" {
				cnt.Config.Labels[labels.LabelUpdateStrategy] = strategy
			}
			fixture := &targetedDocker{containers: []container.InspectResponse{cnt}, created: map[string]string{}}
			dockerClient := newDockerClientForHandler(t, fixture.handler(t))
			store := NewMemoryPendingStore(targetedPending("one", "1.2.0"))
			puller := &fakePuller{}
			service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, PendingStore: store, ImagePuller: puller})
			result, err := service.ApplyPending(t.Context(), Options{})
			if err != nil {
				t.Fatal(err)
			}
			pending, err := store.PendingImageUpdates(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if strategy != "auto" {
				if result.Failed == 0 || len(puller.pulled) != 0 || len(pending) != 1 || fixture.mutations != 0 {
					t.Fatalf("policy without tag opt-in was not respected: %+v", result)
				}
				return
			}
			if result.Failed != 0 || len(puller.pulled) != 1 || len(pending) != 0 || fixture.created["one"] != "app:1.2.0" {
				t.Fatalf("automatic update failed: result %+v, created %v, pending %v", result, fixture.created, pending)
			}
		})
	}
}

func (n *cancelOnNotify) Notify(context.Context, Notification) error {
	n.once.Do(n.cancel)
	return nil
}

func TestApplyPendingTargetedCancelAfterFirstUnit(t *testing.T) {
	fixture := &targetedDocker{containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "1.x")}, created: map[string]string{}}
	dockerClient := newDockerClientForHandler(t, fixture.handler(t))
	store := NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", "1.3.0"))
	puller := &fakePuller{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          puller,
		Notifier:             &cancelOnNotify{cancel: cancel},
	})
	result, err := service.ApplyPending(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingImageUpdates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(puller.pulled) != 1 || puller.pulled[0] != "docker.io/library/app:1.2.0" {
		t.Fatalf("pulls = %#v", puller.pulled)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if _, created := fixture.created["two"]; created || fixture.created["one"] != "app:1.2.0" {
		t.Fatalf("created = %#v", fixture.created)
	}
	if len(pending) != 1 || pending[0].ContainerID != "two" {
		t.Fatalf("pending = %#v", pending)
	}
	if !slices.ContainsFunc(result.Items, func(item ResourceResult) bool {
		return item.ResourceID == "two" && item.Status == StatusFailed && strings.Contains(item.Error, "cancelled")
	}) {
		t.Fatalf("missing cancelled outcome for two: %#v", result.Items)
	}
}

func TestPartitionRestartUnits(t *testing.T) {
	summary := func(project string) container.Summary {
		return container.Summary{Labels: map[string]string{docker.ComposeProjectLabelKey: project}}
	}
	for _, tt := range []struct {
		name       string
		containers []deps.ContainerWithDeps
		plans      map[string]*restartPlan
		marked     []string
		want       [][]string
	}{
		{
			name:       "shared target ref",
			containers: []deps.ContainerWithDeps{{Name: "a"}, {Name: "b"}},
			plans:      map[string]*restartPlan{"a": {newRef: "app:2"}, "b": {newRef: "app:2"}},
			marked:     []string{"a", "b"},
			want:       [][]string{{"a", "b"}},
		},
		{
			name:       "shared compose project",
			containers: []deps.ContainerWithDeps{{Name: "a", Container: summary("p")}, {Name: "b", Container: summary("p")}},
			plans:      map[string]*restartPlan{"a": {newRef: "app:2"}, "b": {newRef: "app:3"}},
			marked:     []string{"a", "b"},
			want:       [][]string{{"a", "b"}},
		},
		{
			name:       "network dependency",
			containers: []deps.ContainerWithDeps{{Name: "a"}, {Name: "b", NetworkDeps: []string{"a"}}},
			plans:      map[string]*restartPlan{"a": {newRef: "app:2"}, "b": {}},
			marked:     []string{"a"},
			want:       [][]string{{"a", "b"}},
		},
		{
			name:       "unrelated split and unmarked dropped",
			containers: []deps.ContainerWithDeps{{Name: "a"}, {Name: "b"}, {Name: "c"}},
			plans:      map[string]*restartPlan{"a": {newRef: "app:2"}, "b": {newRef: "app:3"}, "c": {}},
			marked:     []string{"a", "b"},
			want:       [][]string{{"a"}, {"b"}},
		},
		{
			name:       "unknown dependency ignored",
			containers: []deps.ContainerWithDeps{{Name: "a", DependsOn: []string{"missing"}, Links: []string{"gone"}}, {Name: "b"}},
			plans:      map[string]*restartPlan{"a": {newRef: "app:2"}, "b": {newRef: "app:3"}},
			marked:     []string{"a", "b"},
			want:       [][]string{{"a"}, {"b"}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			marked := map[string]bool{}
			for _, name := range tt.marked {
				marked[name] = true
			}
			var got [][]string
			for _, unit := range partitionRestartUnits(&restartScan{plansByName: tt.plans, markedForRestart: marked, containers: tt.containers}) {
				var names []string
				for _, candidate := range unit {
					names = append(names, candidate.Name)
				}
				got = append(got, names)
			}
			if !slices.EqualFunc(got, tt.want, slices.Equal[[]string]) {
				t.Fatalf("units = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyPendingTargetedSelfContainerIDExcludedFromComposeAndRunsLast(t *testing.T) {
	self := newTargetedContainer("self-id", "1.x")
	self.Config.Labels[docker.ComposeProjectLabelKey] = "stack"
	self.Config.Labels[docker.ComposeServiceLabelKey] = "server"
	sibling := newTargetedContainer("sibling-id", "1.x")
	sibling.Config.Labels[docker.ComposeProjectLabelKey] = "stack"
	sibling.Config.Labels[docker.ComposeServiceLabelKey] = "worker"
	other := newTargetedContainer("other-id", "1.x")

	fixture := &targetedDocker{
		containers: []container.InspectResponse{self, sibling, other},
		created:    map[string]string{},
	}
	adapter := &targetedComposeAdapter{
		fakeProjectUpdater: fakeProjectUpdater{projects: map[string]ComposeProject{"stack": {ID: "project-stack"}}},
		fixture:            fixture,
	}
	var ops []string
	selfUpdater := &recordingSelfUpdater{operations: &ops}
	puller := &fakePuller{after: func(ref string) { ops = append(ops, "pull:"+ref) }}
	store := NewMemoryPendingStore(
		targetedPending("self-id", "1.2.0"),
		targetedPending("sibling-id", "1.3.0"),
		targetedPending("other-id", "1.4.0"),
	)
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         store,
		ImagePuller:          puller,
		ProjectUpdater:       adapter,
		SelfUpdater:          selfUpdater,
		SelfContainerID:      "self-id",
	})

	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil || result.Failed != 0 || result.Updated != 3 {
		t.Fatalf("ApplyPending() = %+v, %v", result, err)
	}
	if _, included := adapter.changes["server"]; included {
		t.Fatalf("self container included in Compose group changes: %#v", adapter.changes)
	}
	if _, ok := adapter.changes["worker"]; !ok {
		t.Fatalf("sibling Compose service missing from changes: %#v", adapter.changes)
	}
	if len(selfUpdater.targets) != 1 || selfUpdater.targets[0].ContainerID != "self-id" {
		t.Fatalf("selfUpdater.targets = %#v, want self-id", selfUpdater.targets)
	}
	// The standalone unit (other-id) must pull before the self-update unit triggers.
	assertOperationsInOrder(t, ops, []string{"pull:docker.io/library/app:1.4.0", "self-update:self-id"})
}

func TestApplyPendingTargetedForceComposeDigestUnchangedSucceeds(t *testing.T) {
	cnt := container.InspectResponse{
		ID:    "web-1",
		Name:  "/web-1",
		Image: "sha256:shared",
		State: &container.State{Running: true},
		Config: &container.Config{
			Image: "app:1.0.0",
			Labels: map[string]string{
				docker.ComposeProjectLabelKey: "stack",
				docker.ComposeServiceLabelKey: "web",
			},
		},
	}
	fixture := &targetedDocker{containers: []container.InspectResponse{cnt}, created: map[string]string{}}
	projectUpdater := &fakeProjectUpdater{projects: map[string]ComposeProject{"stack": {ID: "project-stack"}}}
	store := NewMemoryPendingStore(ImageUpdateRecord{
		ID:          "sha256:shared",
		ContainerID: "web-1",
		Repository:  "app",
		Tag:         "1.0.0",
		HasUpdate:   true,
		UpdateType:  UpdateTypeDigest,
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         store,
		ImagePuller:          &fakePuller{},
		ProjectUpdater:       projectUpdater,
	})

	result, err := service.ApplyPending(t.Context(), Options{Force: true})
	if err != nil || result.Failed != 0 || result.Updated != 1 {
		t.Fatalf("ApplyPending(Force) = %+v, %v", result, err)
	}
	if len(projectUpdater.updateCalls) != 1 {
		t.Fatalf("projectUpdater.updateCalls = %v, want 1", projectUpdater.updateCalls)
	}
}

func TestApplyPendingCachesComposeProjectLookupsAcrossServices(t *testing.T) {
	web := newTargetedContainer("web-1", "1.x")
	web.Config.Labels[docker.ComposeProjectLabelKey] = "stack"
	web.Config.Labels[docker.ComposeServiceLabelKey] = "web"
	worker := newTargetedContainer("worker-1", "1.x")
	worker.Config.Labels[docker.ComposeProjectLabelKey] = "stack"
	worker.Config.Labels[docker.ComposeServiceLabelKey] = "worker"

	fixture := &targetedDocker{containers: []container.InspectResponse{web, worker}, created: map[string]string{}}
	adapter := &targetedComposeAdapter{
		fakeProjectUpdater: fakeProjectUpdater{projects: map[string]ComposeProject{"stack": {ID: "project-stack"}}},
		fixture:            fixture,
	}
	store := NewMemoryPendingStore(targetedPending("web-1", "1.2.0"), targetedPending("worker-1", "1.3.0"))
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         store,
		ImagePuller:          &fakePuller{},
		ProjectUpdater:       adapter,
	})

	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil || result.Failed != 0 || result.Updated != 2 {
		t.Fatalf("ApplyPending() = %+v, %v", result, err)
	}
	if adapter.lookupCalls != 1 {
		t.Fatalf("ProjectByComposeName calls = %d, want 1", adapter.lookupCalls)
	}
}

func TestApplyPendingMixedComposeTagAndImplicitDependent(t *testing.T) {
	web := newTargetedContainer("web-1", "1.x")
	web.Config.Labels[docker.ComposeProjectLabelKey] = "stack"
	web.Config.Labels[docker.ComposeServiceLabelKey] = "web"
	sidecar := container.InspectResponse{
		ID:    "sidecar-1",
		Name:  "/sidecar-1",
		Image: "sha256:sidecar-old",
		State: &container.State{Running: true},
		Config: &container.Config{
			Image: "sidecar:1.0.0",
			Labels: map[string]string{
				docker.ComposeProjectLabelKey: "stack",
				docker.ComposeServiceLabelKey: "sidecar",
				labels.LabelDependsOn:         "web-1",
			},
		},
	}

	fixture := &targetedDocker{containers: []container.InspectResponse{web, sidecar}, created: map[string]string{}}
	adapter := &targetedComposeAdapter{
		fakeProjectUpdater: fakeProjectUpdater{projects: map[string]ComposeProject{"stack": {ID: "project-stack"}}},
		fixture:            fixture,
	}
	store := NewMemoryPendingStore(targetedPending("web-1", "1.2.0"))
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         store,
		ImagePuller:          &fakePuller{},
		ProjectUpdater:       adapter,
	})

	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil || result.Failed != 0 || result.Updated != 1 || result.Restarted != 1 {
		t.Fatalf("ApplyPending() = %+v, %v", result, err)
	}
	if adapter.changes["web"].TargetRef != "docker.io/library/app:1.2.0" || adapter.changes["sidecar"].TargetRef != "sidecar:1.0.0" {
		t.Fatalf("UpdateServiceImages changes = %#v, want web upgraded and sidecar unchanged", adapter.changes)
	}
}

func (s *failOnceClearStore) ClearImageUpdateRecord(ctx context.Context, record ImageUpdateRecord) error {
	if record.ContainerID == s.failContainerID {
		return errors.New("transient store failure")
	}
	return s.PendingStore.ClearImageUpdateRecord(ctx, record)
}

func TestApplyPendingTargetedContinuesClearingAfterClearError(t *testing.T) {
	fixture := &targetedDocker{
		containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), newTargetedContainer("two", "1.x")},
		created:    map[string]string{},
	}
	store := &failOnceClearStore{
		PendingStore:    NewMemoryPendingStore(targetedPending("one", "1.2.0"), targetedPending("two", "1.2.0")),
		failContainerID: "one",
	}
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         store,
		ImagePuller:          &fakePuller{},
	})

	_, err := service.ApplyPending(t.Context(), Options{})
	if err == nil {
		t.Fatal("ApplyPending() error = nil, want clear failure")
	}
	pending, storeErr := store.PendingImageUpdates(t.Context())
	if storeErr != nil {
		t.Fatal(storeErr)
	}
	if len(pending) != 1 || pending[0].ContainerID != "one" {
		t.Fatalf("pending = %#v, want only failed-to-clear record one remaining", pending)
	}
}

func TestApplyPendingTargetedSkipsInspectingIneligibleImplicitCandidates(t *testing.T) {
	disabled := newTargetedContainer("disabled", "1.x")
	disabled.Config.Labels[labels.LabelUpdater] = "false"
	fixture := &targetedDocker{
		containers: []container.InspectResponse{newTargetedContainer("one", "1.x"), disabled},
		created:    map[string]string{},
		inspects:   map[string]int{},
	}
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: newDockerClientForHandler(t, fixture.handler(t))},
		PendingStore:         NewMemoryPendingStore(targetedPending("one", "1.2.0")),
		ImagePuller:          &fakePuller{},
	})

	result, err := service.ApplyPending(t.Context(), Options{})
	if err != nil || result.Updated != 1 || result.Failed != 0 {
		t.Fatalf("ApplyPending() = %+v, %v", result, err)
	}
	if fixture.inspects["disabled"] != 0 {
		t.Fatalf("inspects[disabled] = %d, want 0 for ineligible non-target container", fixture.inspects["disabled"])
	}
}
