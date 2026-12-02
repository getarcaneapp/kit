package updater

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/opencontainers/go-digest"
)

func TestApplyPendingDefaultStoreNoOperations(t *testing.T) {
	service := newServiceForTest(t, Config{})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if got.Checked != 0 || got.Updated != 0 || got.Skipped != 0 || got.Failed != 0 {
		t.Fatalf("ApplyPending() counts = checked:%d updated:%d skipped:%d failed:%d", got.Checked, got.Updated, got.Skipped, got.Failed)
	}
}

func TestApplyPendingDryRunRecordsSkippedImage(t *testing.T) {
	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:         "sha256:old",
		Repository: "nginx",
		Tag:        "1.27",
		HasUpdate:  true,
		UpdateType: UpdateTypeDigest,
	}}}
	recorder := &fakeRunRecorder{}
	puller := &fakePuller{}
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{err: errors.New("not used in dry run")},
		PendingStore:         store,
		RunRecorder:          recorder,
		ImagePuller:          puller,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/nginx:1.27": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{DryRun: true})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if got.Checked != 1 || got.Skipped != 1 || got.Updated != 0 || got.Failed != 0 {
		t.Fatalf("ApplyPending() counts = checked:%d skipped:%d updated:%d failed:%d", got.Checked, got.Skipped, got.Updated, got.Failed)
	}
	if len(puller.pulled) != 0 {
		t.Fatalf("dry run pulled images: %#v", puller.pulled)
	}
	if len(recorder.results) != 1 || recorder.results[0].Status != StatusSkipped {
		t.Fatalf("recorded results = %#v, want one skipped result", recorder.results)
	}
}

func TestApplyPendingSkipsUnchangedPulledImage(t *testing.T) {
	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:         "record-1",
		Repository: "nginx",
		Tag:        "1.27",
		HasUpdate:  true,
		UpdateType: UpdateTypeDigest,
	}}}
	puller := &fakePuller{}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch dockerAPIPath(r.URL.Path) {
		case "/images/nginx:1.27/json":
			writeDockerJSON(t, w, image.InspectResponse{
				ID:       "sha256:same",
				RepoTags: []string{"nginx:1.27"},
			})
		case "/containers/json":
			writeDockerJSON(t, w, []container.Summary{})
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          puller,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/nginx:1.27": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if got.Checked != 1 || got.Updated != 0 || got.Skipped != 1 || got.Failed != 0 {
		t.Fatalf("ApplyPending() counts = checked:%d updated:%d skipped:%d failed:%d", got.Checked, got.Updated, got.Skipped, got.Failed)
	}
	if len(got.Items) != 1 || got.Items[0].Status != StatusUpToDate {
		t.Fatalf("ApplyPending() items = %#v, want one up-to-date item", got.Items)
	}
	if len(puller.pulled) != 1 || puller.pulled[0] != "nginx:1.27" {
		t.Fatalf("pulled images = %#v, want nginx:1.27", puller.pulled)
	}
	if len(store.cleared) != 1 || store.cleared[0] != "record-1" {
		t.Fatalf("cleared records = %#v, want record-1", store.cleared)
	}
}

func TestApplyPendingForceBypassesUnchangedPulledImageSkip(t *testing.T) {
	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:         "record-1",
		Repository: "nginx",
		Tag:        "1.27",
		HasUpdate:  true,
		UpdateType: UpdateTypeDigest,
	}}}
	puller := &fakePuller{}
	var recreated bool
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/images/nginx:1.27/json":
			writeDockerJSON(t, w, image.InspectResponse{
				ID:       "sha256:same",
				RepoTags: []string{"nginx:1.27"},
			})
		case r.Method == http.MethodGet && path == "/images/sha256:same/json":
			writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:same"})
		case r.Method == http.MethodGet && path == "/containers/json":
			writeDockerJSON(t, w, []container.Summary{
				{ID: "nginx-id", Names: []string{"/nginx"}, Image: "nginx:1.27", ImageID: "sha256:same", State: "running"},
			})
		case r.Method == http.MethodGet && path == "/containers/nginx-id/json":
			writeDockerJSON(t, w, container.InspectResponse{
				State:  &container.State{Running: true},
				ID:     "nginx-id",
				Name:   "/nginx",
				Image:  "sha256:same",
				Config: &container.Config{Image: "nginx:1.27"},
			})
		case r.Method == http.MethodPost && path == "/containers/create":
			recreated = true
			writeDockerJSON(t, w, map[string]any{"Id": "new-nginx-id"})
		case r.Method == http.MethodPost && (strings.HasSuffix(path, "/stop") || strings.HasSuffix(path, "/rename") || strings.HasSuffix(path, "/start")):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/containers/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          puller,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/nginx:1.27": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{Force: true})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if !recreated {
		t.Fatalf("forced ApplyPending did not recreate unchanged running container; items=%#v", got.Items)
	}
	if got.Checked != 2 || got.Updated != 2 || got.Skipped != 0 || got.Failed != 0 {
		t.Fatalf("ApplyPending() counts = checked:%d updated:%d skipped:%d failed:%d", got.Checked, got.Updated, got.Skipped, got.Failed)
	}
	if len(got.Items) == 0 || got.Items[0].Status != StatusUpdated {
		t.Fatalf("ApplyPending() first item = %#v, want updated", got.Items)
	}
	if len(store.cleared) != 1 || store.cleared[0] != "record-1" {
		t.Fatalf("cleared records = %#v, want record-1", store.cleared)
	}
}

func TestApplyPendingUsesRecordDigestBeforeResolver(t *testing.T) {
	oldDigest := digest.FromString("old-record-digest").String()
	newDigest := digest.FromString("new-record-digest").String()

	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:           "record-1",
		Repository:   "nginx",
		Tag:          "1.27",
		HasUpdate:    true,
		UpdateType:   UpdateTypeDigest,
		LatestDigest: &newDigest,
	}}}
	pulled := false
	puller := &fakePuller{after: func(string) {
		pulled = true
	}}
	resolver := &countingDigestResolver{digest: oldDigest}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch dockerAPIPath(r.URL.Path) {
		case "/images/nginx:1.27/json", "/images/docker.io/library/nginx:1.27/json":
			if !pulled {
				writeDockerJSON(t, w, image.InspectResponse{
					ID:          "sha256:old-image",
					RepoTags:    []string{"nginx:1.27"},
					RepoDigests: []string{"nginx@" + oldDigest},
				})
				return
			}
			writeDockerJSON(t, w, image.InspectResponse{
				ID:          "sha256:new-image",
				RepoTags:    []string{"nginx:1.27"},
				RepoDigests: []string{"nginx@" + newDigest},
			})
		case "/containers/json":
			writeDockerJSON(t, w, []container.Summary{})
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider:   &fakeDockerClientProvider{client: dockerClient},
		PendingStore:           store,
		ImagePuller:            puller,
		RegistryDigestResolver: resolver,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/nginx:1.27": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if got.Checked != 1 || got.Updated != 1 || got.Skipped != 0 || got.Failed != 0 {
		t.Fatalf("ApplyPending() counts = checked:%d updated:%d skipped:%d failed:%d", got.Checked, got.Updated, got.Skipped, got.Failed)
	}
	if len(got.Items) != 1 || got.Items[0].Status != StatusUpdated {
		t.Fatalf("ApplyPending() items = %#v, want one updated item", got.Items)
	}
	if len(puller.pulled) != 1 || puller.pulled[0] != "nginx:1.27" {
		t.Fatalf("pulled images = %#v, want nginx:1.27", puller.pulled)
	}
	if resolver.calls != 0 {
		t.Fatalf("resolver calls = %d, want 0", resolver.calls)
	}
	if len(store.cleared) != 1 || store.cleared[0] != "record-1" {
		t.Fatalf("cleared records = %#v, want record-1", store.cleared)
	}
}

func TestApplyPendingReportsUpToDateWhenKnownDigestMatchesAnyLocalRepoDigest(t *testing.T) {
	firstDigest := digest.FromString("first-local-digest").String()
	secondDigest := digest.FromString("second-local-digest").String()

	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:           "record-1",
		Repository:   "nginx",
		Tag:          "1.27",
		HasUpdate:    true,
		UpdateType:   UpdateTypeDigest,
		LatestDigest: &secondDigest,
	}}}
	puller := &fakePuller{}
	resolver := &countingDigestResolver{digest: secondDigest}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch dockerAPIPath(r.URL.Path) {
		case "/images/nginx:1.27/json", "/images/docker.io/library/nginx:1.27/json":
			writeDockerJSON(t, w, image.InspectResponse{
				ID:          "sha256:same",
				RepoTags:    []string{"nginx:1.27"},
				RepoDigests: []string{"nginx@" + firstDigest, "nginx@" + secondDigest},
			})
		case "/containers/json":
			writeDockerJSON(t, w, []container.Summary{})
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider:   &fakeDockerClientProvider{client: dockerClient},
		PendingStore:           store,
		ImagePuller:            puller,
		RegistryDigestResolver: resolver,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/nginx:1.27": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if got.Checked != 1 || got.Updated != 0 || got.Skipped != 1 || got.Failed != 0 {
		t.Fatalf("ApplyPending() counts = checked:%d updated:%d skipped:%d failed:%d", got.Checked, got.Updated, got.Skipped, got.Failed)
	}
	if len(got.Items) != 1 || got.Items[0].Status != StatusUpToDate {
		t.Fatalf("ApplyPending() items = %#v, want one up-to-date item", got.Items)
	}
	if len(puller.pulled) != 0 {
		t.Fatalf("pulled images = %#v, want none", puller.pulled)
	}
	if resolver.calls != 0 {
		t.Fatalf("resolver calls = %d, want 0", resolver.calls)
	}
	if len(store.cleared) != 1 || store.cleared[0] != "record-1" {
		t.Fatalf("cleared records = %#v, want record-1", store.cleared)
	}
}

func TestApplyPendingRestartsStaleContainersWhenImageAlreadyPulled(t *testing.T) {
	latestDigest := digest.FromString("latest-app-digest").String()
	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:           "sha256:old-app",
		Repository:   "app",
		Tag:          "1",
		HasUpdate:    true,
		UpdateType:   UpdateTypeDigest,
		LatestDigest: &latestDigest,
	}}}
	puller := &fakePuller{}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && (path == "/images/app:1/json" || path == "/images/docker.io/library/app:1/json"):
			writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:new-app", RepoTags: []string{"app:1"}, RepoDigests: []string{"app@" + latestDigest}})
		case r.Method == http.MethodGet && path == "/containers/json":
			writeDockerJSON(t, w, []container.Summary{
				{ID: "app-id", Names: []string{"/app"}, Image: "app:1", ImageID: "sha256:old-app", State: "running"},
			})
		case r.Method == http.MethodGet && path == "/containers/app-id/json":
			writeDockerJSON(t, w, container.InspectResponse{State: &container.State{Running: true}, ID: "app-id", Name: "/app", Image: "sha256:old-app", Config: &container.Config{Image: "app:1"}})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/stop"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/rename"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/containers/"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/create":
			writeDockerJSON(t, w, map[string]any{"Id": "new-app-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/containers/new-app-id/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          puller,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/app:1": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if len(puller.pulled) != 0 {
		t.Fatalf("pulled images = %#v, want none", puller.pulled)
	}
	if len(got.Items) == 0 || got.Items[0].Status != StatusUpdated {
		t.Fatalf("ApplyPending() first item = %#v, want updated image", got.Items)
	}
	updatedContainer := false
	for _, item := range got.Items {
		if item.ResourceType == ResourceTypeContainer && item.Status == StatusUpdated {
			updatedContainer = true
		}
	}
	if !updatedContainer {
		t.Fatalf("ApplyPending() items = %#v, want updated container result", got.Items)
	}
	if len(store.cleared) != 1 || store.cleared[0] != "sha256:old-app" {
		t.Fatalf("cleared records = %#v, want sha256:old-app", store.cleared)
	}
}

func TestApplyPendingRestartsStaleContainersWhenImageAlreadyPulledWithNonSHARecordID(t *testing.T) {
	latestDigest := digest.FromString("latest-app-digest").String()
	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:           "record-uuid-1",
		Repository:   "app",
		Tag:          "1",
		HasUpdate:    true,
		UpdateType:   UpdateTypeDigest,
		LatestDigest: &latestDigest,
	}}}
	var recreated bool
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && (path == "/images/app:1/json" || path == "/images/docker.io/library/app:1/json"):
			writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:new-app", RepoTags: []string{"app:1"}, RepoDigests: []string{"app@" + latestDigest}})
		case r.Method == http.MethodGet && path == "/images/sha256:old-app/json":
			writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:old-app"})
		case r.Method == http.MethodGet && path == "/containers/json":
			writeDockerJSON(t, w, []container.Summary{
				{ID: "app-id", Names: []string{"/app"}, Image: "app:1", ImageID: "sha256:old-app", State: "running"},
			})
		case r.Method == http.MethodGet && path == "/containers/app-id/json":
			writeDockerJSON(t, w, container.InspectResponse{State: &container.State{Running: true}, ID: "app-id", Name: "/app", Image: "sha256:old-app", Config: &container.Config{Image: "app:1"}})
		case r.Method == http.MethodPost && (strings.HasSuffix(path, "/stop") || strings.HasSuffix(path, "/rename") || strings.HasSuffix(path, "/start")):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/containers/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/containers/create":
			recreated = true
			writeDockerJSON(t, w, map[string]any{"Id": "new-app-id"})
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          &fakePuller{},
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/app:1": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if !recreated {
		t.Fatalf("ApplyPending() did not recreate stale container; items=%#v", got.Items)
	}
}

func TestApplyPendingReusesDockerClientWhileBuildingPlans(t *testing.T) {
	store := &fakePendingStore{records: []ImageUpdateRecord{
		{ID: "sha256:old-one", Repository: "nginx", Tag: "1.27", HasUpdate: true, UpdateType: UpdateTypeDigest},
		{ID: "sha256:old-two", Repository: "redis", Tag: "7", HasUpdate: true, UpdateType: UpdateTypeDigest},
	}}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch dockerAPIPath(r.URL.Path) {
		case "/images/nginx:1.27/json", "/images/redis:7/json":
			http.Error(w, "not found", http.StatusNotFound)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	provider := &fakeDockerClientProvider{client: dockerClient}
	service := newServiceForTest(t, Config{
		DockerClientProvider: provider,
		PendingStore:         store,
		ImagePuller:          &fakePuller{err: errors.New("stop before restart")},
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{
				"docker.io/library/nginx:1.27": {},
				"docker.io/library/redis:7":    {},
			}, nil
		}),
	})

	_, _ = service.ApplyPending(t.Context(), Options{})

	if provider.calls != 1 {
		t.Fatalf("DockerClient calls = %d, want 1 call independent of record count", provider.calls)
	}
}

func TestApplyPendingKeepsPulledRecordWhenRestartFails(t *testing.T) {
	store := &fakePendingStore{records: []ImageUpdateRecord{{
		ID:         "sha256:old-app",
		Repository: "app",
		Tag:        "1",
		HasUpdate:  true,
		UpdateType: UpdateTypeDigest,
	}}}
	pulled := false
	puller := &fakePuller{after: func(string) {
		pulled = true
	}}
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		path := dockerAPIPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/images/app:1/json":
			if pulled {
				writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:new-app"})
				return
			}
			writeDockerJSON(t, w, image.InspectResponse{ID: "sha256:old-app"})
		case r.Method == http.MethodGet && path == "/containers/json":
			writeDockerJSON(t, w, []container.Summary{
				{ID: "app-id", Names: []string{"/app"}, Image: "app:1", ImageID: "sha256:old-app", State: "running"},
			})
		case r.Method == http.MethodGet && path == "/containers/app-id/json":
			writeDockerJSON(t, w, container.InspectResponse{State: &container.State{Running: true}, ID: "app-id", Name: "/app", Image: "sha256:old-app", Config: &container.Config{Image: "app:1"}})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/stop"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/rename"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/containers/"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && path == "/containers/create":
			writeDockerJSON(t, w, map[string]any{"Id": "new-app-id", "Warnings": []string{}})
		case r.Method == http.MethodPost && path == "/containers/new-app-id/start":
			http.Error(w, "start failed", http.StatusInternalServerError)
		case r.Method == http.MethodPost && path == "/containers/new-app-id/stop":
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
	service := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
		PendingStore:         store,
		ImagePuller:          puller,
		UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
			return map[string]struct{}{"docker.io/library/app:1": {}}, nil
		}),
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if len(store.cleared) != 0 {
		t.Fatalf("cleared records = %#v, want none after restart failure; items=%#v", store.cleared, got.Items)
	}
	foundFailedContainer := false
	for _, item := range got.Items {
		if item.ResourceType == ResourceTypeContainer && item.Status == StatusFailed {
			foundFailedContainer = true
		}
	}
	if !foundFailedContainer {
		t.Fatalf("ApplyPending() items = %#v, want failed container result", got.Items)
	}
}

func TestApplyPendingKeepsRecordOnInspectFailureOrBusyContainer(t *testing.T) {
	for _, tt := range []struct {
		name        string
		inspectFail bool
		busy        bool
	}{
		{name: "inspect failure", inspectFail: true},
		{name: "busy container skipped", busy: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakePendingStore{records: []ImageUpdateRecord{{
				ID:         "sha256:old-app",
				Repository: "app",
				Tag:        "1",
				HasUpdate:  true,
				UpdateType: UpdateTypeDigest,
			}}}
			pulled := false
			dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
				path := dockerAPIPath(r.URL.Path)
				switch {
				case r.Method == http.MethodGet && path == "/images/app:1/json":
					id := "sha256:old-app"
					if pulled {
						id = "sha256:new-app"
					}
					writeDockerJSON(t, w, image.InspectResponse{ID: id})
				case r.Method == http.MethodGet && path == "/containers/json":
					writeDockerJSON(t, w, []container.Summary{
						{ID: "app-id", Names: []string{"/app"}, Image: "app:1", ImageID: "sha256:old-app", State: "running"},
					})
				case r.Method == http.MethodGet && path == "/containers/app-id/json":
					if tt.inspectFail {
						http.Error(w, "inspect unavailable", http.StatusInternalServerError)
						return
					}
					writeDockerJSON(t, w, container.InspectResponse{
						State:  &container.State{Running: true},
						ID:     "app-id",
						Name:   "/app",
						Image:  "sha256:old-app",
						Config: &container.Config{Image: "app:1"},
					})
				default:
					http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
				}
			})
			service := newServiceForTest(t, Config{
				DockerClientProvider: &fakeDockerClientProvider{client: dockerClient},
				PendingStore:         store,
				ImagePuller:          &fakePuller{after: func(string) { pulled = true }},
				UsedImageCollector: UsedImageCollectorFunc(func(context.Context) (map[string]struct{}, error) {
					return map[string]struct{}{"docker.io/library/app:1": {}}, nil
				}),
			})
			if tt.busy {
				release, err := service.BeginContainerUpdate("app-id")
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}

			got, err := service.ApplyPending(t.Context(), Options{})
			if err != nil {
				t.Fatalf("ApplyPending() error = %v", err)
			}
			if len(store.cleared) != 0 {
				t.Fatalf("cleared records = %#v, want none; items=%#v", store.cleared, got.Items)
			}
		})
	}
}

func TestApplyPendingIgnoresInactiveTargetedRecords(t *testing.T) {
	next := "1.2.0"
	dockerProvider := &fakeDockerClientProvider{err: errors.New("docker should not be contacted")}
	service := newServiceForTest(t, Config{
		DockerClientProvider: dockerProvider,
		PendingStore: &fakePendingStore{records: []ImageUpdateRecord{{
			ID:            "sha256:app",
			ContainerID:   "app-1",
			Repository:    "app",
			Tag:           "1.0.0",
			LatestVersion: &next,
			UpdateType:    UpdateTypeTag,
			HasUpdate:     false,
		}}},
	})

	got, err := service.ApplyPending(t.Context(), Options{})
	if err != nil {
		t.Fatalf("ApplyPending() error = %v", err)
	}
	if got.Checked != 0 || got.Updated != 0 || got.Failed != 0 || dockerProvider.calls != 0 {
		t.Fatalf("ApplyPending() = %+v, dockerCalls = %d, want no work", got, dockerProvider.calls)
	}
}

// ApplyPending works through the updates a PendingStore reports, then restarts
// the containers still running the images it replaced.
func ExampleService_ApplyPending() {
	store := NewMemoryPendingStore(ImageUpdateRecord{
		ID:         "sha256:old-image-id",
		Repository: "nginx",
		Tag:        "1.27",
		HasUpdate:  true,
		UpdateType: UpdateTypeDigest,
	})

	service, err := New(Config{PendingStore: store})
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		if closeErr := service.Close(); closeErr != nil {
			log.Print(closeErr)
		}
	}()

	// DryRun reports what would change without pulling or recreating anything.
	result, err := service.ApplyPending(context.Background(), Options{DryRun: true})
	if err != nil {
		log.Print(err)
		return
	}
	for _, item := range result.Items {
		fmt.Printf("%s %s: %s -> %s\n", item.ResourceType, item.Status, item.OldImage, item.NewImage)
	}
}
