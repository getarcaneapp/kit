package updater

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/refs"
)

type (
	tagSelectionScenario struct {
		// excluded is a settings exclusion matching the container by name or ID;
		// override sets Options.IgnoreSettingsExclusions.
		excluded   string
		constraint string
		name       string
		// repository is the configured spelling of the current app:1.0.0 image.
		repository      string
		current         string
		wantFailure     bool
		compose         bool
		self            bool
		dry             bool
		force           bool
		override        bool
		unchangedDigest bool
		// compareFails makes every image inspect fail, so the post-pull comparison errors.
		compareFails bool
		disabled     bool
		wantSkipped  bool
	}

	// tagSelectionDocker serves a single container to the updater and
	// records the images it recreates and every mutating request.
	tagSelectionDocker struct {
		current      string
		values       map[string]string
		created      []string
		mutations    int
		compareFails bool
	}

	cancelOnEventRecorder struct {
		cancel context.CancelFunc
		phase  string
	}
)

const (
	tagSelectionContainerID, tagSelectionContainerName = "app", "web"
)

func TestClearPendingRecord(t *testing.T) {
	latest := "1.28"
	tests := []struct {
		name        string
		appliedRef  string
		record      ImageUpdateRecord
		wantCleared bool
	}{
		{
			name:        "digest record cleared by short ref",
			appliedRef:  "nginx:1.27",
			record:      ImageUpdateRecord{ID: "digest-rec", Repository: "nginx", Tag: "1.27", HasUpdate: true, UpdateType: UpdateTypeDigest},
			wantCleared: true,
		},
		{
			name:        "digest record cleared across registry alias",
			appliedRef:  "docker.io/library/nginx:1.27",
			record:      ImageUpdateRecord{ID: "digest-rec", Repository: "nginx", Tag: "1.27", HasUpdate: true, UpdateType: UpdateTypeDigest},
			wantCleared: true,
		},
		{
			name:        "tag record kept when only old tag re-pulled",
			appliedRef:  "docker.io/library/nginx:1.27",
			record:      ImageUpdateRecord{ContainerID: "container", ID: "tag-rec", Repository: "nginx", Tag: "1.27", HasUpdate: true, UpdateType: UpdateTypeTag, LatestVersion: &latest},
			wantCleared: false,
		},
		{
			name:        "scoped tag record cleared when new tag applied",
			appliedRef:  "nginx:1.28",
			record:      ImageUpdateRecord{ContainerID: "container", ID: "tag-rec", Repository: "nginx", Tag: "1.27", HasUpdate: true, UpdateType: UpdateTypeTag, LatestVersion: &latest},
			wantCleared: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakePendingStore{records: []ImageUpdateRecord{tt.record}}
			service := newServiceForTest(t, Config{PendingStore: store})

			service.clearPendingRecord(t.Context(), nil, "container", tt.appliedRef)

			if cleared := len(store.cleared) > 0; cleared != tt.wantCleared {
				t.Fatalf("cleared = %v (%v), want %v", cleared, store.cleared, tt.wantCleared)
			}
		})
	}
}

func TestClearPendingRecordKeepsUnscopedRecordWhileSiblingLags(t *testing.T) {
	record := ImageUpdateRecord{ID: "digest-rec", Repository: "nginx", Tag: "1.27", HasUpdate: true, UpdateType: UpdateTypeDigest}
	for _, tt := range []struct {
		name        string
		siblings    []mobyContainer.Summary
		wantCleared bool
	}{
		{
			name: "outdated sibling keeps shared record",
			siblings: []mobyContainer.Summary{
				{ID: "updated-new", Image: "nginx:1.27", ImageID: "sha256:new", State: "running"},
				{ID: "sibling-old", Image: "nginx:1.27", ImageID: "sha256:old", State: "running"},
			},
			wantCleared: false,
		},
		{
			name: "all siblings current clears shared record",
			siblings: []mobyContainer.Summary{
				{ID: "updated-new", Image: "nginx:1.27", ImageID: "sha256:new", State: "running"},
				{ID: "sibling-new", Image: "nginx:1.27", ImageID: "sha256:new", State: "running"},
			},
			wantCleared: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
				switch dockerAPIPath(r.URL.Path) {
				case "/images/docker.io/library/nginx:1.27/json":
					writeDockerJSON(t, w, mobyImage.InspectResponse{ID: "sha256:new"})
				case "/containers/json":
					writeDockerJSON(t, w, tt.siblings)
				default:
					http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
				}
			})
			store := &fakePendingStore{records: []ImageUpdateRecord{record}}
			service := newServiceForTest(t, Config{PendingStore: store})
			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			service.clearPendingRecord(canceled, dockerClient, "updated-old", "nginx:1.27")
			if cleared := len(store.cleared) > 0; cleared != tt.wantCleared {
				t.Fatalf("cleared = %v (%v), want %v", cleared, store.cleared, tt.wantCleared)
			}
		})
	}
}

func TestUpdateStandaloneContainerRollsBackAndRemovesDanglingCreateOnStartFailure(t *testing.T) {
	var operations []string
	var createdImages []string
	var createdLabels []map[string]string
	recorder := &fakeEventRecorder{}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/images/app:2/json":
			writeDockerJSON(t, w, map[string]any{
				"Id": "sha256:new-image",
				"Config": map[string]any{
					"Labels": map[string]string{
						"org.opencontainers.image.version":  "v2.7.0-next.17",
						"org.opencontainers.image.revision": "new-revision",
						"org.opencontainers.image.source":   "https://image.example/new",
						"org.opencontainers.image.title":    "new-title",
					},
				},
			})
		case r.Method == http.MethodGet && path == "/images/sha256:old-image/json":
			writeDockerJSON(t, w, map[string]any{
				"Id": "sha256:old-image",
				"Config": map[string]any{
					"Labels": map[string]string{
						"org.opencontainers.image.version":  "v2.6.0-next.30",
						"org.opencontainers.image.revision": "old-revision",
						"org.opencontainers.image.source":   "https://image.example/old",
						"org.opencontainers.image.title":    "old-title",
					},
				},
			})
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			operations = append(operations, "stop:old-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			operations = append(operations, "rename:old-id:"+r.URL.Query().Get("name"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && path == "/containers/new-id":
			operations = append(operations, "remove:new-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/create":
			var body mobyContainer.Config
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create body: %v", err)
			}
			createdImages = append(createdImages, body.Image)
			createdLabels = append(createdLabels, body.Labels)
			operations = append(operations, "create:new")
			writeDockerJSON(t, w, map[string]any{"Id": "new-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/containers/new-id/start":
			operations = append(operations, "start:new-id")
			http.Error(w, "start failed", http.StatusInternalServerError)
		case r.Method == http.MethodPost && path == "/containers/old-id/start":
			operations = append(operations, "start:old-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		EventRecorder:        recorder,
	})

	err := service.updateComposeOrStandalone(t.Context(),
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{State: &mobyContainer.State{Running: true}, ID: "old-id", Name: "/app", Image: "sha256:old-image", Config: &mobyContainer.Config{
			Image: "app:1",
			Labels: map[string]string{
				"org.opencontainers.image.version":  "v2.6.0-next.30",
				"org.opencontainers.image.revision": "old-revision",
				"org.opencontainers.image.source":   "https://container.example/override",
				"com.docker.compose.image":          "sha256:old-image",
				"com.example.custom":                "keep",
			},
		}},
		"app:2",
	)

	if err == nil {
		t.Fatal("updateComposeOrStandalone() error = nil, want start failure with rollback outcome")
	}
	if !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("error = %q, want rollback succeeded detail", err.Error())
	}
	if len(createdImages) != 1 || createdImages[0] != "app:2" {
		t.Fatalf("created images = %#v, want only the new ref", createdImages)
	}
	// Labels equal to the old image's were inherited, so they are dropped for the daemon to merge in the new image's.
	for _, key := range []string{"org.opencontainers.image.version", "org.opencontainers.image.revision", "org.opencontainers.image.title"} {
		if got, ok := createdLabels[0][key]; ok {
			t.Fatalf("new container %s = %q, want inherited label left to the image", key, got)
		}
	}
	if got := createdLabels[0]["org.opencontainers.image.source"]; got != "https://container.example/override" {
		t.Fatalf("new container OCI source = %q, want container override", got)
	}
	if got := createdLabels[0]["com.example.custom"]; got != "keep" {
		t.Fatalf("new container custom label = %q, want keep", got)
	}
	if got := createdLabels[0]["com.docker.compose.image"]; got != "sha256:new-image" {
		t.Fatalf("new container Compose image = %q, want sha256:new-image", got)
	}
	if len(operations) < 2 || !strings.HasPrefix(operations[1], "rename:old-id:app-arcane-update-") {
		t.Fatalf("operations = %#v, want old container renamed to a backup name", operations)
	}
	assertOperationsInOrder(t, operations, []string{
		"stop:old-id",
		operations[1],
		"create:new",
		"start:new-id",
		"remove:new-id",
		"rename:old-id:app",
		"start:old-id",
	})
	for _, operation := range operations {
		if operation == "remove:old-id" {
			t.Fatalf("operations = %#v, did not expect the backup to be removed after a failed update", operations)
		}
	}
	var sawCleanup, sawRollback bool
	for _, event := range recorder.events {
		if event.Phase == "container_cleanup" {
			sawCleanup = true
		}
		if event.Phase == "container_rollback" {
			sawRollback = true
		}
	}
	if !sawCleanup || !sawRollback {
		t.Fatalf("events = %#v, want cleanup and rollback events", recorder.events)
	}
}

func TestUpdateStandaloneContainerRestoresBackupAfterCallerCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var operations []string
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/images/"):
			writeDockerJSON(t, w, map[string]any{"Id": "sha256:old-image"})
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			operations = append(operations, "stop:old-id")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			operations = append(operations, "rename:old-id:"+r.URL.Query().Get("name"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/create":
			operations = append(operations, "create:new")
			cancel()
			http.Error(w, "create failed", http.StatusInternalServerError)
		case r.Method == http.MethodPost && path == "/containers/old-id/start":
			operations = append(operations, "start:old-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}})

	err := service.updateComposeOrStandalone(ctx,
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{
			State:  &mobyContainer.State{Running: true},
			ID:     "old-id",
			Name:   "/app",
			Image:  "sha256:old-image",
			Config: &mobyContainer.Config{Image: "app:1"},
		},
		"app:2",
	)

	if err == nil || !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("updateComposeOrStandalone() error = %v, want rollback succeeded after caller cancel", err)
	}
	assertOperationsInOrder(t, operations, []string{"stop:old-id", "create:new", "rename:old-id:app", "start:old-id"})
}

func TestUpdateStandaloneContainerRemovesCreatedContainerWhenExtraNetworkConnectTimesOut(t *testing.T) {
	var operationsMu sync.Mutex
	var operations []string
	removedNew := false
	appendOperation := func(operation string) {
		operationsMu.Lock()
		defer operationsMu.Unlock()
		operations = append(operations, operation)
	}
	newContainerRemoved := func() bool {
		operationsMu.Lock()
		defer operationsMu.Unlock()
		return removedNew
	}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			appendOperation("stop:old-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			if r.URL.Query().Get("name") == "app" && !newContainerRemoved() {
				http.Error(w, "name already in use", http.StatusConflict)
				return
			}
			appendOperation("rename:old-id:" + r.URL.Query().Get("name"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/create":
			appendOperation("create:new")
			writeDockerJSON(t, w, map[string]any{"Id": "new-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/networks/secondary/connect":
			var body struct {
				Container string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode network connect body: %v", err)
			}
			appendOperation("connect:secondary:" + body.Container)
			if body.Container != "new-id" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			time.Sleep(50 * time.Millisecond)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && path == "/containers/new-id":
			operationsMu.Lock()
			removedNew = true
			operations = append(operations, "remove:new-id")
			operationsMu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/old-id/start":
			appendOperation("start:old-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		OperationTimeout:     10 * time.Millisecond,
	})

	err := service.updateComposeOrStandalone(t.Context(),
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{
			State:  &mobyContainer.State{Running: true},
			ID:     "old-id",
			Name:   "/app",
			Image:  "sha256:old-image",
			Config: &mobyContainer.Config{Image: "app:1"},
			NetworkSettings: &mobyContainer.NetworkSettings{Networks: map[string]*mobyNetwork.EndpointSettings{
				"primary":   {},
				"secondary": {},
			}},
		},
		"app:2",
	)

	if err == nil {
		t.Fatal("updateComposeOrStandalone() error = nil, want network timeout with rollback outcome")
	}
	if !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("error = %q, want rollback succeeded detail", err.Error())
	}
	operationsMu.Lock()
	gotOperations := slices.Clone(operations)
	operationsMu.Unlock()
	assertOperationsInOrder(t, gotOperations, []string{
		"create:new",
		"connect:secondary:new-id",
		"remove:new-id",
		"rename:old-id:app",
		"start:old-id",
	})
}

func TestUpdateStandaloneContainerTreatsAmbiguousStartErrorAsSuccessWhenInspectRunning(t *testing.T) {
	var operations []string
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			operations = append(operations, "stop:old-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			operations = append(operations, "rename:old-id")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && path == "/containers/old-id":
			operations = append(operations, "remove:old-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/create":
			operations = append(operations, "create:"+r.URL.Query().Get("name"))
			writeDockerJSON(t, w, map[string]any{"Id": "new-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/containers/new-id/start":
			operations = append(operations, "start:new-id")
			closeHTTPConnection(t, w)
		case r.Method == http.MethodGet && path == "/containers/new-id/json":
			operations = append(operations, "inspect:new-id")
			writeDockerJSON(t, w, mobyContainer.InspectResponse{
				ID:    "new-id",
				Name:  "/app",
				Image: "sha256:new-image",
				State: &mobyContainer.State{Running: true, Status: mobyContainer.StateRunning},
			})
		case r.Method == http.MethodDelete && path == "/containers/new-id":
			operations = append(operations, "remove:new-id")
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
	})

	err := service.updateComposeOrStandalone(t.Context(),
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{State: &mobyContainer.State{Running: true}, ID: "old-id", Name: "/app", Image: "sha256:old-image", Config: &mobyContainer.Config{Image: "app:1"}},
		"app:2",
	)
	if err != nil {
		t.Fatalf("updateComposeOrStandalone() error = %v, want nil after inspect confirms running", err)
	}
	assertOperationsInOrder(t, operations, []string{
		"rename:old-id",
		"create:app",
		"start:new-id",
		"inspect:new-id",
		"remove:old-id",
	})
	for _, operation := range operations {
		if operation == "remove:new-id" {
			t.Fatalf("operations = %#v, did not expect removal after inspect confirms running", operations)
		}
	}
}

func TestUpdateStandaloneContainerRollsBackAmbiguousStartErrorWhenInspectNotRunning(t *testing.T) {
	var operations []string
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			operations = append(operations, "stop:old-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			operations = append(operations, "rename:old-id:"+r.URL.Query().Get("name"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && path == "/containers/new-id":
			operations = append(operations, "remove:new-id")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/create":
			operations = append(operations, "create:new")
			writeDockerJSON(t, w, map[string]any{"Id": "new-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/containers/new-id/start":
			operations = append(operations, "start:new-id")
			closeHTTPConnection(t, w)
		case r.Method == http.MethodGet && path == "/containers/new-id/json":
			operations = append(operations, "inspect:new-id")
			writeDockerJSON(t, w, mobyContainer.InspectResponse{
				ID:    "new-id",
				Name:  "/app",
				Image: "sha256:new-image",
				State: &mobyContainer.State{Running: false, Status: mobyContainer.StateExited},
			})
		case r.Method == http.MethodPost && path == "/containers/old-id/start":
			operations = append(operations, "start:old-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
	})

	err := service.updateComposeOrStandalone(t.Context(),
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{State: &mobyContainer.State{Running: true}, ID: "old-id", Name: "/app", Image: "sha256:old-image", Config: &mobyContainer.Config{Image: "app:1"}},
		"app:2",
	)

	if err == nil {
		t.Fatal("updateComposeOrStandalone() error = nil, want ambiguous start failure with rollback outcome")
	}
	if !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("error = %q, want rollback succeeded detail", err.Error())
	}
	assertOperationsInOrder(t, operations, []string{
		"start:new-id",
		"inspect:new-id",
		"remove:new-id",
		"rename:old-id:app",
		"start:old-id",
	})
}

func TestServiceFallsBackToStandaloneWhenComposeProjectUnresolved(t *testing.T) {
	projectUpdater := &fakeProjectUpdater{projects: map[string]ComposeProject{}}
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{err: errors.New("no docker in test")},
		ProjectUpdater:       projectUpdater,
	})
	err := service.updateComposeOrStandalone(t.Context(), mobyContainer.Summary{
		ID: "container-1",
	}, mobyContainer.InspectResponse{
		Config: &mobyContainer.Config{Image: "nginx:latest", Labels: map[string]string{
			"com.docker.compose.project": "app",
			"com.docker.compose.service": "web",
		}},
	}, "nginx:latest")
	// The unresolved project must route to the standalone path, which is the
	// first caller of the (failing) docker client in this setup.
	if err == nil || !strings.Contains(err.Error(), "docker connect") {
		t.Fatalf("updateComposeOrStandalone() error = %v, want standalone-path docker connect error", err)
	}
	if len(projectUpdater.updateCalls) != 0 {
		t.Fatalf("UpdateServices called %v times for unresolved project, want 0", len(projectUpdater.updateCalls))
	}
}

func TestUpdateComposeServiceVerifiesOldImageReplaced(t *testing.T) {
	for _, tt := range []struct {
		name, runningID, pulledID string
		wantErr                   bool
	}{
		{name: "replaced", runningID: "sha256:new", pulledID: "sha256:new"},
		{name: "still old", runningID: "sha256:old", pulledID: "sha256:new", wantErr: true},
		{name: "forced unchanged", runningID: "sha256:old", pulledID: "sha256:old"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
				switch dockerAPIPath(r.URL.Path) {
				case "/images/app:1/json":
					writeDockerJSON(t, w, map[string]any{"Id": tt.pulledID})
				case "/containers/json":
					writeDockerJSON(t, w, []mobyContainer.Summary{{ID: "web-new", ImageID: tt.runningID, State: mobyContainer.StateRunning}})
				default:
					http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
				}
			})
			projectUpdater := &fakeProjectUpdater{projects: map[string]ComposeProject{"app": {ID: "project-app", Name: "app"}}}
			service := newServiceForTest(t, Config{
				DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
				ProjectUpdater:       projectUpdater,
			})

			err := service.updateComposeOrStandalone(t.Context(), mobyContainer.Summary{ID: "web-old"}, mobyContainer.InspectResponse{
				ID:    "web-old",
				Image: "sha256:old",
				Config: &mobyContainer.Config{
					Image:  "app:1",
					Labels: map[string]string{"com.docker.compose.project": "app", "com.docker.compose.service": "web"},
				},
			}, "app:1")

			if (err != nil) != tt.wantErr {
				t.Fatalf("updateComposeOrStandalone() error = %v, wantErr %v", err, tt.wantErr)
			}
			if len(projectUpdater.updateCalls) != 1 {
				t.Fatalf("UpdateServices calls = %v, want 1", projectUpdater.updateCalls)
			}
		})
	}
}

func TestUpdateContainerTagSelection(t *testing.T) {
	const containerID, containerName = tagSelectionContainerID, tagSelectionContainerName
	for _, scenario := range []tagSelectionScenario{
		{name: "same digest still changes standalone reference"},
		{name: "dry run selects target", dry: true},
		{name: "self receives new tag", self: true},
		{name: "explicit docker hub spelling kept", repository: "docker.io/library/app"},
		{name: "custom registry spelling kept", repository: "ghcr.io/acme/app"},
		{name: "force respects constraint", force: true, constraint: "1.0.x"},
		{name: "force rejects invalid constraint", force: true, constraint: "bad", wantFailure: true},
		{name: "disabled force", force: true, disabled: true, wantSkipped: true},
		{name: "digest pin force", force: true, current: "app@sha256:" + strings.Repeat("a", 64), wantSkipped: true},
		{name: "image ID force", force: true, current: "sha256:" + strings.Repeat("a", 64), wantSkipped: true},
		{name: "compose unsupported before pull", compose: true, wantFailure: true},
		{name: "settings exclusion by name skips", excluded: containerName, wantSkipped: true},
		{name: "settings exclusion by ID skips", excluded: containerID, wantSkipped: true},
		{name: "force does not bypass settings exclusion", force: true, excluded: containerName, wantSkipped: true},
		{name: "override updates excluded name", excluded: containerName, override: true},
		{name: "override updates excluded ID", excluded: containerID, override: true},
		{name: "override previews excluded container", excluded: containerName, override: true, dry: true},
		{name: "override updates disabled label", excluded: containerName, override: true, disabled: true},
		{name: "override keeps digest pin", excluded: containerName, override: true, current: "app@sha256:" + strings.Repeat("a", 64), wantSkipped: true},
		{name: "override keeps image ID", excluded: containerName, override: true, current: "sha256:" + strings.Repeat("a", 64), wantSkipped: true},
		{name: "override rejects invalid constraint", excluded: containerName, override: true, constraint: "bad", wantFailure: true},
		{name: "override respects constraint", excluded: containerName, override: true, force: true, constraint: "1.0.x"},
		{name: "override keeps unchanged digest", excluded: containerName, override: true, unchangedDigest: true},
		{name: "failed digest comparison leaves container running", unchangedDigest: true, compareFails: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runTagSelectionScenario(t, scenario)
		})
	}
}

func newTagSelectionDocker(scenario tagSelectionScenario) *tagSelectionDocker {
	current := scenario.current
	if current == "" {
		current = cmp.Or(scenario.repository, "app") + ":1.0.0"
	}
	values := map[string]string{labels.LabelUpdateStrategy: "tag"}
	if scenario.unchangedDigest {
		values[labels.LabelUpdateStrategy] = "digest"
	}
	if scenario.constraint != "" {
		values[labels.LabelUpdateConstraint] = scenario.constraint
	}
	if scenario.disabled {
		values[labels.LabelUpdater] = "false"
	}
	if scenario.compose {
		values["com.docker.compose.project"] = "project"
		values["com.docker.compose.service"] = "web"
	}
	return &tagSelectionDocker{current: current, values: values, compareFails: scenario.compareFails}
}

func (d *tagSelectionDocker) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	const containerID, containerName = tagSelectionContainerID, tagSelectionContainerName
	return func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		if r.Method != http.MethodGet {
			d.mutations++
		}
		switch {
		case path == "/containers/json":
			writeDockerJSON(t, w, []mobyContainer.Summary{{ID: containerID, Names: []string{"/" + containerName}, Image: d.current, ImageID: "same", Labels: d.values}})
		case path == "/containers/"+containerID+"/json":
			writeDockerJSON(t, w, mobyContainer.InspectResponse{
				State: &mobyContainer.State{Running: true},
				ID:    containerID, Name: "/" + containerName, Image: "same",
				Config: &mobyContainer.Config{Image: d.current, Labels: d.values}, HostConfig: &mobyContainer.HostConfig{},
			})
		case strings.HasPrefix(path, "/images/") && d.compareFails:
			http.Error(w, "inspect failed", http.StatusInternalServerError)
		case strings.HasPrefix(path, "/images/"):
			writeDockerJSON(t, w, map[string]any{"Id": "same", "Config": map[string]any{}})
		case path == "/info":
			writeDockerJSON(t, w, map[string]any{})
		case path == "/version":
			writeDockerJSON(t, w, map[string]string{"ApiVersion": "1.41"})
		case path == "/containers/create":
			var config mobyContainer.Config
			if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
				t.Error(err)
			}
			d.created = append(d.created, config.Image)
			writeDockerJSON(t, w, map[string]string{"Id": "new"})
		case strings.HasSuffix(path, "/stop") || strings.HasSuffix(path, "/start") || strings.HasSuffix(path, "/rename") || r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected "+path, http.StatusNotFound)
		}
	}
}

func runTagSelectionScenario(t *testing.T, scenario tagSelectionScenario) {
	t.Helper()
	docker := newTagSelectionDocker(scenario)
	dockerClient := newDockerClientForHandler(t, docker.handler(t))
	puller := &fakePuller{}
	lister := &testTagLister{tags: []string{"1.1.0", "2.0.0"}}
	self := &fakeSelfUpdater{}
	settings := &fakeSettings{}
	if scenario.excluded != "" {
		settings.excluded = []string{scenario.excluded}
	}
	cfg := Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}, RegistryTagLister: lister, ImagePuller: puller, SelfUpdater: self, Settings: settings}
	if scenario.self {
		cfg.SelfContainerID = tagSelectionContainerID
	}
	service := newServiceForTest(t, cfg)
	result, err := service.UpdateContainer(t.Context(), tagSelectionContainerID, Options{DryRun: scenario.dry, Force: scenario.force, IgnoreSettingsExclusions: scenario.override})
	if err != nil {
		t.Fatal(err)
	}
	if scenario.excluded != "" && (len(settings.excluded) != 1 || settings.excluded[0] != scenario.excluded) {
		t.Fatalf("settings exclusion changed: %v", settings.excluded)
	}
	if scenario.wantFailure {
		if result.Failed != 1 || docker.mutations != 0 || len(puller.pulled) != 0 {
			t.Fatalf("expected safe failure: %+v, pulls %v", result, puller.pulled)
		}
		return
	}
	if scenario.wantSkipped {
		if result.Skipped != 1 || lister.calls != 0 || docker.mutations != 0 || len(puller.pulled) != 0 {
			t.Fatalf("expected ineligible: %+v", result)
		}
		return
	}
	if scenario.compareFails {
		if result.Failed != 1 || result.Updated != 0 || docker.mutations != 0 || len(puller.pulled) != 1 {
			t.Fatalf("expected a failed comparison to leave the container running: %+v, pulls %v", result, puller.pulled)
		}
		return
	}
	if scenario.unchangedDigest {
		if result.Skipped != 1 || result.Updated != 0 || docker.mutations != 0 || len(puller.pulled) != 1 {
			t.Fatalf("expected unchanged image to be left alone: %+v, pulls %v", result, puller.pulled)
		}
		return
	}
	assertTagSelectionUpdated(t, scenario, result, docker, puller, self)
}

func assertTagSelectionUpdated(t *testing.T, scenario tagSelectionScenario, result *Result, docker *tagSelectionDocker, puller *fakePuller, self *fakeSelfUpdater) {
	t.Helper()
	wantCreated := cmp.Or(scenario.repository, "app") + ":1.1.0"
	if scenario.constraint != "" {
		wantCreated = cmp.Or(scenario.repository, "app") + ":1.0.0"
	}
	want := refs.NormalizeImageUpdateRef(wantCreated)
	if scenario.dry {
		if len(result.Items) != 1 || result.Items[0].NewImage != want || !result.Items[0].UpdateAvailable || docker.mutations != 0 || len(puller.pulled) != 0 {
			t.Fatalf("bad preview: %+v", result)
		}
		return
	}
	if result.Updated != 1 || len(puller.pulled) != 1 || puller.pulled[0] != want {
		t.Fatalf("result %+v, pulls %v", result, puller.pulled)
	}
	if scenario.self {
		if len(self.targets) != 1 || self.targets[0].NewImageRef != want || docker.mutations != 0 {
			t.Fatalf("bad self targets %+v", self.targets)
		}
	} else if len(docker.created) != 1 || docker.created[0] != wantCreated {
		t.Fatalf("created %v", docker.created)
	}
}

func TestUpdateStandaloneContainerRollbackFromImageIDRecordsConfiguredImage(t *testing.T) {
	oldImageID := "sha256:" + strings.Repeat("a", 64)
	var created []mobyContainer.Config
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/images/"):
			writeDockerJSON(t, w, map[string]any{"Id": oldImageID, "Config": map[string]any{}})
		case path == "/version":
			writeDockerJSON(t, w, map[string]string{"ApiVersion": "1.41"})
		case path == "/info":
			writeDockerJSON(t, w, map[string]any{})
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/old-id/wait":
			writeDockerJSON(t, w, map[string]any{"StatusCode": 0})
		case r.Method == http.MethodPost && path == "/containers/create":
			var body mobyContainer.Config
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create body: %v", err)
			}
			created = append(created, body)
			if body.Image == "app:2" {
				http.Error(w, "create failed", http.StatusInternalServerError)
				return
			}
			writeDockerJSON(t, w, map[string]any{"Id": "rollback-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/containers/rollback-id/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}})

	err := service.updateComposeOrStandalone(t.Context(),
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{
			State:      &mobyContainer.State{Running: true},
			ID:         "old-id",
			Name:       "/app",
			Image:      oldImageID,
			Config:     &mobyContainer.Config{Image: "app:1", Labels: map[string]string{"com.example.custom": "keep"}},
			HostConfig: &mobyContainer.HostConfig{AutoRemove: true},
		},
		"app:2",
	)

	if err == nil || !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("updateComposeOrStandalone() error = %v, want rollback succeeded", err)
	}
	if len(created) != 2 || created[1].Image != oldImageID {
		t.Fatalf("created = %+v, want the new ref then a rollback from the old image ID", created)
	}
	if got := created[1].Labels[labels.LabelConfiguredImage]; got != "app:1" {
		t.Fatalf("rollback %s = %q, want app:1", labels.LabelConfiguredImage, got)
	}
	if got := created[1].Labels["com.example.custom"]; got != "keep" {
		t.Fatalf("rollback custom label = %q, want keep", got)
	}
}

func TestContainerRunFromImageIDWithConfiguredImageKeepsUpdating(t *testing.T) {
	oldImageID, newImageID := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	remote := "sha256:" + strings.Repeat("c", 64)
	containerLabels := map[string]string{
		labels.LabelUpdateStrategy:  "digest",
		labels.LabelConfiguredImage: "app:1.0.0",
	}
	var created []mobyContainer.Config
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case path == "/containers/json":
			writeDockerJSON(t, w, []mobyContainer.Summary{{ID: "app", Names: []string{"/web"}, Image: oldImageID, ImageID: oldImageID, Labels: containerLabels}})
		case path == "/containers/app/json":
			writeDockerJSON(t, w, mobyContainer.InspectResponse{
				State:      &mobyContainer.State{Running: true},
				ID:         "app",
				Name:       "/web",
				Image:      oldImageID,
				Config:     &mobyContainer.Config{Image: oldImageID, Labels: containerLabels},
				HostConfig: &mobyContainer.HostConfig{AutoRemove: true},
			})
		case path == "/images/"+oldImageID+"/json":
			writeDockerJSON(t, w, map[string]any{"Id": oldImageID, "RepoDigests": []string{"app@sha256:" + strings.Repeat("d", 64)}, "Config": map[string]any{}})
		case strings.HasPrefix(path, "/images/"):
			writeDockerJSON(t, w, map[string]any{"Id": newImageID, "Config": map[string]any{}})
		case path == "/version":
			writeDockerJSON(t, w, map[string]string{"ApiVersion": "1.41"})
		case path == "/info":
			writeDockerJSON(t, w, map[string]any{})
		case path == "/containers/app/wait":
			writeDockerJSON(t, w, map[string]any{"StatusCode": 0})
		case path == "/containers/create":
			var body mobyContainer.Config
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create body: %v", err)
			}
			created = append(created, body)
			writeDockerJSON(t, w, map[string]string{"Id": "new"})
		case strings.HasSuffix(path, "/stop") || strings.HasSuffix(path, "/start"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected "+r.Method+" "+path, http.StatusNotFound)
		}
	})
	puller := &fakePuller{}
	service := newServiceForTest(t, Config{
		DockerClientProvider:   &fakeDockerClientProvider{client: dockerClient},
		RegistryDigestResolver: &countingDigestResolver{digest: remote},
		ImagePuller:            puller,
	})

	check, err := service.CheckContainerUpdate(t.Context(), "app")
	if err != nil {
		t.Fatal(err)
	}
	if check.Reason != "" || !check.UpdateAvailable || check.CurrentRef != "docker.io/library/app:1.0.0" {
		t.Fatalf("CheckContainerUpdate() = %+v, want an update for the configured ref", check)
	}

	result, err := service.UpdateContainer(t.Context(), "app", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Updated != 1 || len(puller.pulled) != 1 || puller.pulled[0] != "docker.io/library/app:1.0.0" {
		t.Fatalf("UpdateContainer() = %+v, pulls %v, want the configured ref pulled and applied", result, puller.pulled)
	}
	if len(created) != 1 || created[0].Image != "app:1.0.0" {
		t.Fatalf("created = %+v, want the configured ref", created)
	}
	if got, ok := created[0].Labels[labels.LabelConfiguredImage]; ok {
		t.Fatalf("recreated %s = %q, want it dropped", labels.LabelConfiguredImage, got)
	}
}

func TestUpdateStandaloneContainerIgnoresEventRecorderError(t *testing.T) {
	var operations []string
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/images/"):
			writeDockerJSON(t, w, map[string]any{"Id": "sha256:img", "Config": map[string]any{}})
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			operations = append(operations, "stop:old-id")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			operations = append(operations, "rename:old-id")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/create":
			operations = append(operations, "create:new")
			writeDockerJSON(t, w, map[string]any{"Id": "new-id"})
		case r.Method == http.MethodPost && path == "/containers/new-id/start":
			operations = append(operations, "start:new-id")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && path == "/containers/old-id":
			operations = append(operations, "remove:old-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, path)
			http.NotFound(w, r)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		EventRecorder:        &fakeEventRecorder{err: errors.New("audit store unavailable")},
	})

	err := service.updateComposeOrStandalone(t.Context(),
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{
			State:  &mobyContainer.State{Running: true},
			ID:     "old-id",
			Name:   "/app",
			Image:  "sha256:old-img",
			Config: &mobyContainer.Config{Image: "app:1"},
		},
		"app:2",
	)
	if err != nil {
		t.Fatalf("updateComposeOrStandalone() error = %v, want nil despite EventRecorder failure", err)
	}
	assertOperationsInOrder(t, operations, []string{"stop:old-id", "rename:old-id", "create:new", "start:new-id", "remove:old-id"})
}

func TestUpdateContainerRejectsEmptyAndMissingID(t *testing.T) {
	var inspected []string
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		if r.Method == http.MethodGet && strings.HasPrefix(path, "/containers/") && strings.HasSuffix(path, "/json") {
			inspected = append(inspected, strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/json"))
			http.Error(w, `{"message":"No such container"}`, http.StatusNotFound)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, path)
		http.NotFound(w, r)
	})
	service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: dockerClient}})

	if _, err := service.UpdateContainer(t.Context(), "   ", Options{}); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("UpdateContainer(empty) error = %v, want ErrContainerNotFound", err)
	}
	if len(inspected) != 0 {
		t.Fatalf("empty ID reached Docker: %v", inspected)
	}
	if _, err := service.UpdateContainer(t.Context(), "missing-id", Options{}); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("UpdateContainer(missing) error = %v, want ErrContainerNotFound", err)
	}
	if !slices.Equal(inspected, []string{"missing-id"}) {
		t.Fatalf("inspected = %v, want [missing-id]", inspected)
	}
}

func (r cancelOnEventRecorder) RecordEvent(_ context.Context, event Event) error {
	if event.Phase == r.phase {
		r.cancel()
	}
	return nil
}

func TestStopAndRenameRestartsContainerOnRenameFailureAndSurvivesCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var operations []string
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodPost && path == "/containers/old-id/stop":
			operations = append(operations, "stop:old-id")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/old-id/rename":
			operations = append(operations, "rename:old-id")
			http.Error(w, "name conflict", http.StatusConflict)
		case r.Method == http.MethodPost && path == "/containers/old-id/start":
			operations = append(operations, "start:old-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, path)
			http.NotFound(w, r)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		EventRecorder:        cancelOnEventRecorder{cancel: cancel, phase: "container_stop"},
	})

	_, err := service.stopAndRenameStandaloneContainer(ctx, dockerClient,
		mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}},
		mobyContainer.InspectResponse{ID: "old-id", Name: "/app", State: &mobyContainer.State{Running: true}},
	)
	if err == nil || !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("stopAndRenameStandaloneContainer() error = %v, want rename error with rollback succeeded", err)
	}
	assertOperationsInOrder(t, operations, []string{"stop:old-id", "rename:old-id", "start:old-id"})
}

func TestUpdateContainerSkipsDockerSocketProxy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch dockerAPIPath(r.URL.Path) {
		case "/containers/proxy-id/json":
			writeDockerJSON(t, w, mobyContainer.InspectResponse{
				ID:     "proxy-id",
				Name:   "/docker-socket-proxy",
				Image:  "sha256:proxy-old",
				State:  &mobyContainer.State{Running: true},
				Config: &mobyContainer.Config{Image: "tecnativa/docker-socket-proxy:latest"},
			})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://docker-socket-proxy:2375"),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithDialContext(func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}),
	)
	if err != nil {
		t.Fatalf("new docker client: %v", err)
	}
	t.Cleanup(func() { _ = dockerClient.Close() })

	puller := &fakePuller{}
	recorder := &fakeRunRecorder{}
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		ImagePuller:          puller,
		RunRecorder:          recorder,
	})
	res, err := service.UpdateContainer(t.Context(), "proxy-id", Options{})
	if err != nil {
		t.Fatalf("UpdateContainer() error = %v", err)
	}
	if res.Skipped != 1 || res.Updated != 0 || len(puller.pulled) != 0 {
		t.Fatalf("UpdateContainer() = %+v, pulled=%v, want skipped without pull", res, puller.pulled)
	}
	if len(recorder.results) != 1 || recorder.results[0].ResourceID != "proxy-id" || recorder.results[0].Status != StatusSkipped {
		t.Fatalf("RunRecorder results = %#v, want one skipped proxy result", recorder.results)
	}
}

func TestAutoRemoveVolumeSafety(t *testing.T) {
	for _, tc := range []struct {
		name   string
		binds  []string
		mounts []mobyMount.Mount
		unsafe bool
	}{
		{name: "image volume", unsafe: true},
		{name: "anonymous bind", binds: []string{"/data"}, unsafe: true},
		{name: "anonymous mount", mounts: []mobyMount.Mount{{Type: mobyMount.TypeVolume, Target: "/data"}}, unsafe: true},
		{name: "named bind", binds: []string{"db:/data:ro"}},
		{name: "named mount", mounts: []mobyMount.Mount{{Type: mobyMount.TypeVolume, Target: "/data", Source: "db"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspect := mobyContainer.InspectResponse{
				HostConfig: &mobyContainer.HostConfig{
					AutoRemove: true,
					Binds:      tc.binds,
					Mounts:     tc.mounts,
				},
				Mounts: []mobyContainer.MountPoint{{
					Type:        mobyMount.TypeVolume,
					Destination: "/data",
					Name:        "db",
				}},
			}
			if got := hasAnonymousVolume(inspect); got != tc.unsafe {
				t.Fatalf("anonymous = %v", got)
			}
			if tc.unsafe {
				client := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected Docker request %s", r.URL) })
				service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: client}})
				if _, err := service.stopAndRenameStandaloneContainer(t.Context(), client, mobyContainer.Summary{ID: "app"}, inspect); err == nil || !strings.Contains(err.Error(), "anonymous volume") {
					t.Fatalf("expected refusal before stop, got %v", err)
				}
			}
		})
	}
}

func TestUpdateStandaloneContainerWithRemovedNetwork(t *testing.T) {
	for _, tc := range []struct {
		networks map[string]*mobyNetwork.EndpointSettings
		name     string
		mode     string
		engine   string
		wantErr  string
		want     []string
		badImage bool
	}{
		{
			name:     "attached elsewhere updates",
			networks: map[string]*mobyNetwork.EndpointSettings{"keep": {}},
			want:     []string{"stop:old-id", "rename:old-id", "create:app:2:", "start:new-id", "remove:old-id"},
		},
		{
			name:     "attached elsewhere rolls back from the old image",
			networks: map[string]*mobyNetwork.EndpointSettings{"keep": {}},
			badImage: true,
			want:     []string{"stop:old-id", "rename:old-id", "create:app:2:", "start:new-id", "remove:new-id", "create:sha256:old:", "start:new-id", "remove:old-id"},
			wantErr:  "rollback succeeded",
		},
		{
			name:    "no networks stays running",
			wantErr: "refusing to stop",
		},
		{
			name:   "podman pasta is not a removed network",
			mode:   "pasta",
			engine: "Podman Engine",
			want:   []string{"stop:old-id", "rename:old-id", "create:app:2:pasta", "start:new-id", "remove:old-id"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var operations []string
			client := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
				parts := strings.Split(strings.Trim(dockerAPIPath(r.URL.Path), "/"), "/")
				switch {
				case r.Method == http.MethodGet && (parts[0] == "version" || parts[0] == "info"):
					writeDockerJSON(t, w, map[string]any{"Components": []map[string]any{{"Name": tc.engine}}})
				case r.Method == http.MethodPost && parts[1] == "create":
					var body mobyContainer.CreateRequest
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode create body: %v", err)
					}
					operations = append(operations, "create:"+body.Image+":"+string(body.HostConfig.NetworkMode))
					writeDockerJSON(t, w, map[string]any{"Id": "new-id"})
				case r.Method == http.MethodPost && parts[2] == "start" && tc.badImage && !slices.Contains(operations, "create:sha256:old:"):
					operations = append(operations, "start:"+parts[1])
					http.Error(w, "start failed", http.StatusInternalServerError)
				case r.Method == http.MethodPost:
					operations = append(operations, parts[2]+":"+parts[1])
				case r.Method == http.MethodDelete:
					operations = append(operations, "remove:"+parts[1])
				default:
					http.NotFound(w, r)
				}
			})
			service := newServiceForTest(t, Config{DockerClientProvider: &fakeDockerClientProvider{client: client}})
			err := service.updateComposeOrStandalone(t.Context(), mobyContainer.Summary{ID: "old-id", Names: []string{"/app"}}, mobyContainer.InspectResponse{
				ID:              "old-id",
				Name:            "/app",
				Image:           "sha256:old",
				State:           &mobyContainer.State{Running: true},
				Config:          &mobyContainer.Config{Image: "app:1"},
				HostConfig:      &mobyContainer.HostConfig{NetworkMode: mobyContainer.NetworkMode(cmp.Or(tc.mode, "lost"))},
				NetworkSettings: &mobyContainer.NetworkSettings{Networks: tc.networks},
			}, "app:2")
			if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if !slices.Equal(operations, tc.want) {
				t.Fatalf("operations = %v, want %v", operations, tc.want)
			}
		})
	}
}
