package digestcheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	ocidigest "github.com/opencontainers/go-digest"
)

type (
	fakeRemoteResolver struct {
		digest string
	}
)

func (f fakeRemoteResolver) ImageDigest(ctx context.Context, imageRef string) (string, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	return f.digest, nil
}

func newDockerClientForImageInspect(t *testing.T, imageRef string, repoDigests []string, imageID string) *client.Client {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trimmed := strings.TrimPrefix(r.URL.Path, "/")
		version, rest, ok := strings.Cut(trimmed, "/")
		if ok && strings.HasPrefix(version, "v") {
			trimmed = rest
		}
		if r.Method != http.MethodGet || trimmed != "images/"+imageRef+"/json" {
			http.Error(w, "unexpected path: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(image.InspectResponse{ID: imageID, RepoDigests: repoDigests}); err != nil {
			t.Fatalf("encode image inspect response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient, err := client.New(client.WithHost(server.URL), client.WithAPIVersion("1.41"))
	if err != nil {
		t.Fatalf("new docker client: %v", err)
	}
	return dockerClient
}

func TestCheckerCheckImageNeedsUpdateSkipsDigestPinnedReference(t *testing.T) {
	pinnedDigest := ocidigest.FromString("pinned-newt").String()
	imageRef := "ghcr.io/fosrl/newt@" + pinnedDigest

	got := NewChecker(CheckerConfig{}).CheckImageNeedsUpdate(t.Context(), imageRef)

	if got.Error != nil {
		t.Fatalf("CheckImageNeedsUpdate() error = %v, want nil", got.Error)
	}
	if got.NeedsUpdate {
		t.Fatal("CheckImageNeedsUpdate() NeedsUpdate = true, want false")
	}
	if got.CheckedViaAPI {
		t.Fatal("CheckImageNeedsUpdate() CheckedViaAPI = true, want false")
	}
	if got.LocalDigest != pinnedDigest {
		t.Fatalf("CheckImageNeedsUpdate() LocalDigest = %q, want %q", got.LocalDigest, pinnedDigest)
	}
	if got.RemoteDigest != pinnedDigest {
		t.Fatalf("CheckImageNeedsUpdate() RemoteDigest = %q, want %q", got.RemoteDigest, pinnedDigest)
	}
}

func TestCheckerCheckImageNeedsUpdateMatchesManifestListRepoDigest(t *testing.T) {
	listDigest := ocidigest.FromString("manifest-list").String()
	resolver := fakeRemoteResolver{digest: listDigest}
	dockerClient := newDockerClientForImageInspect(t, "docker.io/library/app:1", []string{"docker.io/library/app@" + listDigest}, "sha256:platform-image")

	got := NewChecker(CheckerConfig{DockerClient: dockerClient, DigestResolver: resolver}).CheckImageNeedsUpdate(t.Context(), "docker.io/library/app:1")

	if got.Error != nil {
		t.Fatalf("CheckImageNeedsUpdate() error = %v", got.Error)
	}
	if got.NeedsUpdate {
		t.Fatalf("CheckImageNeedsUpdate() NeedsUpdate = true, want false; result=%#v", got)
	}
	if !got.CheckedViaAPI {
		t.Fatal("CheckImageNeedsUpdate() CheckedViaAPI = false, want true")
	}
}

func TestCheckerCheckImageNeedsUpdateTreatsPlatformDigestMismatchAsUpdate(t *testing.T) {
	listDigest := ocidigest.FromString("manifest-list").String()
	platformDigest := ocidigest.FromString("platform-manifest").String()
	resolver := fakeRemoteResolver{digest: listDigest}
	dockerClient := newDockerClientForImageInspect(t, "docker.io/library/app:1", []string{"docker.io/library/app@" + platformDigest}, "sha256:platform-image")

	got := NewChecker(CheckerConfig{DockerClient: dockerClient, DigestResolver: resolver}).CheckImageNeedsUpdate(t.Context(), "docker.io/library/app:1")

	if got.Error != nil {
		t.Fatalf("CheckImageNeedsUpdate() error = %v", got.Error)
	}
	if !got.NeedsUpdate {
		t.Fatalf("CheckImageNeedsUpdate() NeedsUpdate = false, want documented mismatch behavior; result=%#v", got)
	}
}

func TestCheckerCheckImageNeedsUpdateNormalizesRemoteDigest(t *testing.T) {
	listDigest := ocidigest.FromString("manifest-list").String()
	dockerClient := newDockerClientForImageInspect(t, "docker.io/library/app:1", []string{"docker.io/library/app@" + listDigest}, "sha256:platform-image")

	got := NewChecker(CheckerConfig{
		DockerClient:   dockerClient,
		DigestResolver: fakeRemoteResolver{digest: "  " + listDigest + "\n"},
	}).CheckImageNeedsUpdate(t.Context(), "docker.io/library/app:1")

	if got.Error != nil {
		t.Fatalf("CheckImageNeedsUpdate() error = %v, want nil", got.Error)
	}
	if got.NeedsUpdate {
		t.Fatalf("CheckImageNeedsUpdate() NeedsUpdate = true, want false; result=%#v", got)
	}
	if got.RemoteDigest != listDigest {
		t.Fatalf("CheckImageNeedsUpdate() RemoteDigest = %q, want %q", got.RemoteDigest, listDigest)
	}

	invalid := NewChecker(CheckerConfig{
		DockerClient:   dockerClient,
		DigestResolver: fakeRemoteResolver{digest: "not-a-digest"},
	}).CheckImageNeedsUpdate(t.Context(), "docker.io/library/app:1")
	if invalid.Error == nil || invalid.NeedsUpdate {
		t.Fatalf("CheckImageNeedsUpdate(invalid) = %#v, want error and NeedsUpdate=false", invalid)
	}
}

func TestCheckerGetImageIDsForRefSkipsUnnormalizableRefAndCanceledContext(t *testing.T) {
	var listCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/images/json") {
			listCalls++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]image.Summary{{ID: "sha256:dangling", RepoTags: []string{"<none>:<none>"}}})
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	dockerClient, err := client.New(client.WithHost(server.URL), client.WithAPIVersion("1.41"))
	if err != nil {
		t.Fatalf("new docker client: %v", err)
	}
	checker := NewChecker(CheckerConfig{DockerClient: dockerClient})

	pinnedRef := "app@" + ocidigest.FromString("pinned").String()
	ids, err := checker.GetImageIDsForRef(t.Context(), pinnedRef)
	if err != nil || len(ids) != 0 || listCalls != 0 {
		t.Fatalf("GetImageIDsForRef(pinned) = (%#v, %v), listCalls = %d, want (nil, nil), 0", ids, err, listCalls)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if ids, err = checker.GetImageIDsForRef(canceled, "nginx:1.27"); err == nil || len(ids) != 0 || listCalls != 0 {
		t.Fatalf("GetImageIDsForRef(canceled) = (%#v, %v), listCalls = %d, want canceled error and 0 listCalls", ids, err, listCalls)
	}
}
