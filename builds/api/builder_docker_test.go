package api

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/moby/buildkit/session"
	"github.com/moby/buildkit/session/auth"
	mobyBuild "github.com/moby/moby/api/types/build"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyClient "github.com/moby/moby/client"
)

type (
	countingRegistryAuthProvider struct {
		authConfigs map[string]mobyRegistry.AuthConfig
		calls       atomic.Int32
	}

	tarEntry struct {
		header *tar.Header
		body   string
	}
)

func readTarEntries(t *testing.T, r io.ReadCloser) map[string]tarEntry {
	t.Helper()
	defer func() { _ = r.Close() }()

	entries := map[string]tarEntry{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}
		require.NoError(t, err)
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		entries[strings.TrimSuffix(hdr.Name, "/")] = tarEntry{header: hdr, body: string(body)}
	}
}

func TestPrepareDockerBuildInput_RejectsMultiPlatform(t *testing.T) {
	contextDir := createBuildContextWithDockerfile(t)
	req := BuildRequest{
		ContextDir: contextDir,
		Dockerfile: "Dockerfile",
		Platforms:  []string{"linux/amd64", "linux/arm64"},
	}

	_, err := prepareDockerBuildInput(req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not support multi-platform builds")
}

func TestBuildDockerImageOptions_UsesBuildkitAndIncludesAuthConfigs(t *testing.T) {
	contextDir := createBuildContextWithDockerfile(t)
	req := BuildRequest{
		ContextDir: contextDir,
		Dockerfile: "Dockerfile",
		Tags:       []string{"ghcr.io/getarcaneapp/arcane:test"},
		Platforms:  []string{"linux/amd64"},
	}
	input, err := prepareDockerBuildInput(req)
	require.NoError(t, err)

	authConfigs := map[string]mobyRegistry.AuthConfig{
		"ghcr.io": {
			Username:      "db-user",
			Password:      "db-token",
			ServerAddress: "ghcr.io",
		},
	}

	buildOpts, err := buildDockerImageOptions(req, input, "Dockerfile", authConfigs)
	require.NoError(t, err)
	require.NotNil(t, buildOpts.AuthConfigs)
	assert.Equal(t, authConfigs, buildOpts.AuthConfigs)
	assert.Equal(t, mobyBuild.BuilderBuildKit, buildOpts.Version)
	require.Len(t, buildOpts.Platforms, 1)
	assert.Equal(t, "linux", buildOpts.Platforms[0].OS)
	assert.Equal(t, "amd64", buildOpts.Platforms[0].Architecture)
}

func TestBuildDockerImageOptions_EmptyAuthConfigsBecomesNil(t *testing.T) {
	contextDir := createBuildContextWithDockerfile(t)
	req := BuildRequest{
		ContextDir: contextDir,
		Dockerfile: "Dockerfile",
		Tags:       []string{"ghcr.io/getarcaneapp/arcane:test"},
	}
	input, err := prepareDockerBuildInput(req)
	require.NoError(t, err)

	buildOpts, err := buildDockerImageOptions(req, input, "Dockerfile", map[string]mobyRegistry.AuthConfig{})
	require.NoError(t, err)
	assert.Nil(t, buildOpts.AuthConfigs)
}

func TestPerformDockerBuild_KeepsSessionActiveForRegistryAuth(t *testing.T) {
	testCases := []struct {
		name               string
		registryProvider   RegistryAuthProvider
		expectedUsername   string
		expectedCredential string
	}{
		{name: "anonymous"},
		{
			name: "saved registry credentials",
			registryProvider: fakeRegistryAuthProvider{authConfigs: map[string]mobyRegistry.AuthConfig{
				"registry.example.com": {
					Username:      "db-user",
					Password:      "db-token",
					ServerAddress: "registry.example.com",
				},
			}},
			expectedUsername:   "db-user",
			expectedCredential: "db-token",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("DOCKER_CONFIG", t.TempDir())

			sessionManager, err := session.NewManager()
			require.NoError(t, err)
			managerCtx, cancelManager := context.WithCancel(t.Context())
			defer cancelManager()

			sessionIDCh := make(chan string, 1)
			credentialsCh := make(chan *auth.CredentialsResponse, 1)
			serverErrCh := make(chan error, 2)
			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/session"):
					if handleErr := sessionManager.HandleHTTPRequest(managerCtx, w, r); handleErr != nil {
						serverErrCh <- fmt.Errorf("handle session request: %w", handleErr)
					}
				case strings.HasSuffix(r.URL.Path, "/build"):
					if _, copyErr := io.Copy(io.Discard, r.Body); copyErr != nil {
						http.Error(w, copyErr.Error(), http.StatusInternalServerError)
						serverErrCh <- fmt.Errorf("consume build context: %w", copyErr)
						return
					}

					sessionID := r.URL.Query().Get("session")
					sessionIDCh <- sessionID
					lookupCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
					defer cancel()
					caller, lookupErr := sessionManager.Get(lookupCtx, sessionID, false)
					if lookupErr != nil {
						http.Error(w, lookupErr.Error(), http.StatusInternalServerError)
						serverErrCh <- fmt.Errorf("resolve build session: %w", lookupErr)
						return
					}

					credentials, credentialsErr := auth.NewAuthClient(caller.Conn()).Credentials(lookupCtx, &auth.CredentialsRequest{
						Host: "registry.example.com",
					})
					if credentialsErr != nil {
						http.Error(w, credentialsErr.Error(), http.StatusInternalServerError)
						serverErrCh <- fmt.Errorf("resolve registry credentials: %w", credentialsErr)
						return
					}
					credentialsCh <- credentials

					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, "{\"stream\":\"build complete\\n\"}\n")
				default:
					http.NotFound(w, r)
				}
			}))
			server.Start()

			dockerClient, err := mobyClient.New(
				mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
				mobyClient.WithAPIVersion("1.54"),
			)
			require.NoError(t, err)
			defer func() { _ = dockerClient.Close() }()

			service := &Service{registryAuthProvider: testCase.registryProvider}
			var progress bytes.Buffer
			_, err = service.performDockerBuild(
				t.Context(),
				dockerClient,
				strings.NewReader("build context"),
				mobyClient.ImageBuildOptions{Version: mobyBuild.BuilderBuildKit},
				&progress,
			)
			require.NoError(t, err)
			assert.Contains(t, progress.String(), "build complete")

			sessionID := <-sessionIDCh
			assert.NotEmpty(t, sessionID)
			credentials := <-credentialsCh
			assert.Equal(t, testCase.expectedUsername, credentials.Username)
			assert.Equal(t, testCase.expectedCredential, credentials.Secret)
			select {
			case serverErr := <-serverErrCh:
				require.NoError(t, serverErr)
			default:
			}

			cancelManager()
			require.Eventually(t, func() bool {
				caller, lookupErr := sessionManager.Get(t.Context(), sessionID, true)
				return lookupErr == nil && caller == nil
			}, time.Second, 10*time.Millisecond)
		})
	}
}

func TestPerformDockerBuild_ClosesSessionOnBuildError(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())

	sessionManager, err := session.NewManager()
	require.NoError(t, err)
	managerCtx, cancelManager := context.WithCancel(t.Context())
	defer cancelManager()

	sessionIDCh := make(chan string, 1)
	serverErrCh := make(chan error, 2)
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/session"):
			if handleErr := sessionManager.HandleHTTPRequest(managerCtx, w, r); handleErr != nil {
				serverErrCh <- fmt.Errorf("handle session request: %w", handleErr)
			}
		case strings.HasSuffix(r.URL.Path, "/build"):
			if _, copyErr := io.Copy(io.Discard, r.Body); copyErr != nil {
				http.Error(w, copyErr.Error(), http.StatusInternalServerError)
				serverErrCh <- fmt.Errorf("consume build context: %w", copyErr)
				return
			}

			sessionID := r.URL.Query().Get("session")
			sessionIDCh <- sessionID
			lookupCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			caller, lookupErr := sessionManager.Get(lookupCtx, sessionID, false)
			if lookupErr != nil || caller == nil {
				if lookupErr == nil {
					lookupErr = fmt.Errorf("session %q was not registered", sessionID)
				}
				serverErrCh <- lookupErr
			}
			http.Error(w, "build failed", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	server.Start()

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
		mobyClient.WithAPIVersion("1.54"),
	)
	require.NoError(t, err)
	defer func() { _ = dockerClient.Close() }()

	service := &Service{}
	_, err = service.performDockerBuild(
		t.Context(),
		dockerClient,
		strings.NewReader("build context"),
		mobyClient.ImageBuildOptions{Version: mobyBuild.BuilderBuildKit},
		io.Discard,
	)
	require.ErrorContains(t, err, "build failed")

	sessionID := <-sessionIDCh
	assert.NotEmpty(t, sessionID)
	select {
	case serverErr := <-serverErrCh:
		require.NoError(t, serverErr)
	default:
	}
	cancelManager()
	require.Eventually(t, func() bool {
		caller, lookupErr := sessionManager.Get(t.Context(), sessionID, true)
		return lookupErr == nil && caller == nil
	}, time.Second, 10*time.Millisecond)
}

func TestPerformDockerBuild_SucceedsWhenBuildFinishesBeforeSessionDial(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())

	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/session"):
			<-r.Context().Done()
		case strings.HasSuffix(r.URL.Path, "/build"):
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{\"stream\":\"cached build\\n\"}\n{\"id\":\"moby.image.id\",\"aux\":{\"ID\":\"sha256:deadbeef\"}}\n")
		default:
			http.NotFound(w, r)
		}
	}))
	server.Start()

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
		mobyClient.WithAPIVersion("1.54"),
	)
	require.NoError(t, err)
	defer func() { _ = dockerClient.Close() }()

	service := &Service{}
	digest, err := service.performDockerBuild(
		t.Context(),
		dockerClient,
		strings.NewReader("build context"),
		mobyClient.ImageBuildOptions{Version: mobyBuild.BuilderBuildKit},
		io.Discard,
	)
	require.NoError(t, err)
	assert.Equal(t, "sha256:deadbeef", digest)
}

func TestBuildImage_PodmanBuildsWithoutSession(t *testing.T) {
	testCases := []struct {
		name       string
		dockerfile string
		buildBody  string
		wantErr    string
		wantBuild  bool
	}{
		{name: "success", dockerfile: "FROM alpine:3.20\n", buildBody: "{\"stream\":\"Successfully tagged app:test\\n\"}\n", wantBuild: true},
		{name: "build failure", dockerfile: "FROM alpine:3.20\n", buildBody: "{\"errorDetail\":{\"message\":\"exit status 7\"},\"error\":\"exit status 7\"}\n", wantErr: "exit status 7", wantBuild: true},
		{name: "needs BuildKit", dockerfile: "FROM alpine:3.20\nRUN --mount=type=cache,target=/c true\n", wantErr: "Podman does not provide"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("DOCKER_CONFIG", t.TempDir())

			var sessionCalls atomic.Int32
			registryConfigCh := make(chan string, 1)
			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/_ping"):
					w.Header().Set("Builder-Version", "1")
				case strings.HasSuffix(r.URL.Path, "/version"):
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"Platform":{"Name":"linux/amd64/fedora-45"},"Components":[{"Name":"Podman Engine","Version":"6.2.1"}]}`)
				case strings.HasSuffix(r.URL.Path, "/build"):
					_, _ = io.Copy(io.Discard, r.Body)
					registryConfigCh <- r.Header.Get("X-Registry-Config")
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, testCase.buildBody)
				default:
					if strings.HasSuffix(r.URL.Path, "/session") {
						sessionCalls.Add(1)
					}
					http.NotFound(w, r)
				}
			}))
			server.Start()

			dockerClient, err := mobyClient.New(
				mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
				mobyClient.WithAPIVersion("1.44"),
			)
			require.NoError(t, err)
			defer func() { _ = dockerClient.Close() }()

			authConfigs := map[string]mobyRegistry.AuthConfig{"registry.example.com": {Username: "db-user", Password: "db-token"}}
			service, err := NewService(Config{
				SettingsProvider:     testSettingsProvider{},
				DockerClientProvider: testDockerClientProvider{client: dockerClient},
				RegistryAuthProvider: fakeRegistryAuthProvider{authConfigs: authConfigs},
			})
			require.NoError(t, err)

			_, err = service.BuildImage(t.Context(), BuildRequest{
				ContextDir:       t.TempDir(),
				DockerfileInline: testCase.dockerfile,
				Tags:             []string{"app:test"},
			}, io.Discard, "")
			if testCase.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, testCase.wantErr)
			}
			assert.Equal(t, int32(0), sessionCalls.Load())
			require.Len(t, registryConfigCh, map[bool]int{true: 1}[testCase.wantBuild])
			if testCase.wantBuild {
				raw, decodeErr := base64.URLEncoding.DecodeString(<-registryConfigCh)
				require.NoError(t, decodeErr)
				assert.Contains(t, string(raw), "db-token")
			}
		})
	}
}

func TestOpenDockerBuildContext_StagesInlineDockerfile(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "app.txt"), []byte("hello\n"), 0o644))

	req := BuildRequest{
		ContextDir:       contextDir,
		DockerfileInline: "FROM alpine:3.20\nCOPY app.txt /app.txt\n",
	}

	input, err := prepareDockerBuildInput(req)
	require.NoError(t, err)

	buildContext, dockerfileForBuild, err := openDockerBuildContext(input.buildFilesystemInput)
	require.NoError(t, err)

	entries := readTarEntries(t, buildContext)
	assert.Equal(t, "FROM alpine:3.20\nCOPY app.txt /app.txt\n", entries[dockerfileForBuild].body)
	assert.Equal(t, "hello\n", entries["app.txt"].body)
}

func TestOpenDockerBuildContext_StagesDockerfileExcludedByDockerignore(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte("FROM alpine:3.20\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, ".dockerignore"), []byte("**/Dockerfile*\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "app.txt"), []byte("hello\n"), 0o644))

	req := BuildRequest{
		ContextDir: contextDir,
		Dockerfile: "Dockerfile",
	}

	input, err := prepareDockerBuildInput(req)
	require.NoError(t, err)

	buildContext, dockerfileForBuild, err := openDockerBuildContext(input.buildFilesystemInput)
	require.NoError(t, err)

	assert.Equal(t, ".arcane.external.Dockerfile", dockerfileForBuild)
	entries := readTarEntries(t, buildContext)
	assert.Equal(t, "FROM alpine:3.20\n", entries[dockerfileForBuild].body)
	assert.Equal(t, "hello\n", entries["app.txt"].body)
}

func TestOpenDockerBuildContext_AppliesDockerignoreWhenStaging(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(contextDir, "secret"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "secret", "key"), []byte("x"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(contextDir, "logs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "logs", "a.log"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "logs", "keep.log"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "app.txt"), []byte("hello\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, ".dockerignore"), []byte("secret\nlogs\n!logs/keep.log\n"), 0o644))

	buildContext, _, err := openDockerBuildContext(buildFilesystemInput{
		contextDir:           contextDir,
		relDockerfile:        ".arcane.inline.Dockerfile",
		dockerfileInline:     "FROM alpine:3.20\n",
		dockerfileOutsideCtx: true,
	})
	require.NoError(t, err)

	entries := readTarEntries(t, buildContext)
	for _, gone := range []string{"secret", "secret/key", "logs/a.log"} {
		assert.NotContains(t, entries, gone)
	}
	for _, kept := range []string{"app.txt", "logs/keep.log", ".dockerignore", ".arcane.inline.Dockerfile"} {
		assert.Contains(t, entries, kept)
	}
}

func TestDockerfileExcludedByDockerignore_ReturnsScannerError(t *testing.T) {
	contextDir := t.TempDir()
	tooLongPattern := strings.Repeat("a", bufio.MaxScanTokenSize+1)
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, ".dockerignore"), []byte(tooLongPattern), 0o644))

	excluded, err := dockerfileExcludedByDockerignore(contextDir, "Dockerfile")
	require.Error(t, err)
	assert.False(t, excluded)
	assert.Contains(t, err.Error(), "failed to read .dockerignore")
}

func TestOpenDockerBuildContext_StagesDockerfileExcludedByRootedDockerignorePattern(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte("FROM alpine:3.20\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, ".dockerignore"), []byte("/Dockerfile\n"), 0o644))

	input, err := prepareDockerBuildInput(BuildRequest{ContextDir: contextDir, Dockerfile: "Dockerfile"})
	require.NoError(t, err)
	assert.True(t, input.dockerfileOutsideCtx)

	buildContext, dockerfileForBuild, err := openDockerBuildContext(input.buildFilesystemInput)
	require.NoError(t, err)

	assert.Equal(t, ".arcane.external.Dockerfile", dockerfileForBuild)
	entries := readTarEntries(t, buildContext)
	assert.Equal(t, "FROM alpine:3.20\n", entries[dockerfileForBuild].body)
}

func TestReadDockerignore_ReturnsOpenError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced on Windows or when running as root")
	}

	contextDir := t.TempDir()
	ignorePath := filepath.Join(contextDir, ".dockerignore")
	require.NoError(t, os.WriteFile(ignorePath, []byte("Dockerfile\n"), 0o000))

	patterns, err := readDockerignore(contextDir, "")
	require.Error(t, err)
	assert.Nil(t, patterns)
	assert.Contains(t, err.Error(), "failed to read .dockerignore")
}

func TestReadDockerignore_MissingFileHasNoPatterns(t *testing.T) {
	patterns, err := readDockerignore(t.TempDir(), "")
	require.NoError(t, err)
	assert.Nil(t, patterns)
}

func TestPrepareBuildFilesystemInput_DotDotPrefixedDockerfileIsInsideContext(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "..Dockerfile"), []byte("FROM alpine:3.20\n"), 0o644))

	input, err := prepareBuildFilesystemInput(BuildRequest{ContextDir: contextDir, Dockerfile: "..Dockerfile"})
	require.NoError(t, err)
	assert.False(t, input.dockerfileOutsideCtx)
	assert.Equal(t, "..Dockerfile", input.relDockerfile)
}

func TestParseUlimits(t *testing.T) {
	testCases := []struct {
		name    string
		values  map[string]string
		want    []*mobyContainer.Ulimit
		wantErr bool
	}{
		{name: "soft and hard", values: map[string]string{"nofile": "1024:2048"}, want: []*mobyContainer.Ulimit{{Name: "nofile", Soft: 1024, Hard: 2048}}},
		{name: "single value sets soft and hard", values: map[string]string{"nofile": "4096"}, want: []*mobyContainer.Ulimit{{Name: "nofile", Soft: 4096, Hard: 4096}}},
		{name: "sorted by name", values: map[string]string{"nproc": "10", "nofile": "20"}, want: []*mobyContainer.Ulimit{{Name: "nofile", Soft: 20, Hard: 20}, {Name: "nproc", Soft: 10, Hard: 10}}},
		{name: "empty map", values: map[string]string{}, want: nil},
		{name: "soft above hard", values: map[string]string{"nofile": "2048:1024"}, wantErr: true},
		{name: "unknown name", values: map[string]string{"bogus": "1"}, wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseUlimits(tc.values)
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid ulimit")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPrepareBuildFilesystemInput_RejectsEmptyContextDir(t *testing.T) {
	_, err := prepareBuildFilesystemInput(BuildRequest{})
	require.ErrorAs(t, err, new(*BuildContextDirRequiredError))
}

func TestPrepareDockerBuildInput_RejectsInvalidUlimit(t *testing.T) {
	_, err := prepareDockerBuildInput(BuildRequest{
		ContextDir: createBuildContextWithDockerfile(t),
		Dockerfile: "Dockerfile",
		Ulimits:    map[string]string{"nofile": "2048:1024"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid ulimit")
}

func TestBuildDockerImageOptions_NormalizesPlatformArchitecture(t *testing.T) {
	req := BuildRequest{
		ContextDir: createBuildContextWithDockerfile(t),
		Dockerfile: "Dockerfile",
		Platforms:  []string{"linux/x86_64"},
	}
	input, err := prepareDockerBuildInput(req)
	require.NoError(t, err)

	buildOpts, err := buildDockerImageOptions(req, input, "Dockerfile", nil)
	require.NoError(t, err)
	require.Len(t, buildOpts.Platforms, 1)
	assert.Equal(t, "linux", buildOpts.Platforms[0].OS)
	assert.Equal(t, "amd64", buildOpts.Platforms[0].Architecture)
}

func (c *countingRegistryAuthProvider) GetAllRegistryAuthConfigs(_ context.Context) (map[string]mobyRegistry.AuthConfig, error) {
	c.calls.Add(1)
	return c.authConfigs, nil
}

func TestPushDockerImages_LoadsRegistryAuthOnce(t *testing.T) {
	var authHeaders []string
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/push") {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("X-Registry-Auth"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"status\":\"pushed\"}\n")
	}))
	t.Cleanup(server.Close)

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
		mobyClient.WithAPIVersion("1.54"),
	)
	require.NoError(t, err)
	defer func() { _ = dockerClient.Close() }()

	provider := &countingRegistryAuthProvider{authConfigs: map[string]mobyRegistry.AuthConfig{
		"registry.example.com": {
			Username: "user",
			Password: "token",
		},
	}}
	service := &Service{registryAuthProvider: provider}
	require.NoError(t, service.pushDockerImages(t.Context(), dockerClient, []string{
		"registry.example.com/app:1",
		"registry.example.com/app:latest",
		"registry.example.com/app:stable",
	}, io.Discard))

	assert.Equal(t, int32(1), provider.calls.Load())
	require.Len(t, authHeaders, 3)
	for _, header := range authHeaders {
		assert.NotEmpty(t, header)
	}
}

func TestBuildWithDocker_KeepsStagedDockerfileWhenDockerignoreMatchesPattern(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	contextDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, ".dockerignore"), []byte("*.Dockerfile\nignored.txt\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "app.txt"), []byte("hello\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "ignored.txt"), []byte("secret\n"), 0o644))

	entriesCh := make(chan []string, 1)
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/session"):
			<-r.Context().Done()
		case strings.HasSuffix(r.URL.Path, "/build"):
			var names []string
			tr := tar.NewReader(r.Body)
			for {
				hdr, err := tr.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				names = append(names, hdr.Name)
			}
			entriesCh <- names
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{\"stream\":\"ok\\n\"}\n")
		default:
			http.NotFound(w, r)
		}
	}))
	server.Start()

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
		mobyClient.WithAPIVersion("1.54"),
	)
	require.NoError(t, err)
	defer func() { _ = dockerClient.Close() }()

	req := BuildRequest{
		ContextDir:       contextDir,
		DockerfileInline: "FROM alpine:3.20\nCOPY app.txt /app.txt\n",
		Tags:             []string{"arcane.local/app:test"},
		Load:             true,
	}
	fsInput, err := prepareBuildFilesystemInput(req)
	require.NoError(t, err)

	service := &Service{dockerClientProvider: testDockerClientProvider{client: dockerClient}}
	_, err = service.buildWithDocker(t.Context(), req, fsInput, io.Discard)
	require.NoError(t, err)

	names := <-entriesCh
	assert.Contains(t, names, ".arcane.inline.Dockerfile")
	assert.Contains(t, names, "app.txt")
	assert.NotContains(t, names, "ignored.txt")
}

func TestLookupRegistryAuth_NormalizesURLKeys(t *testing.T) {
	authConfigs := map[string]mobyRegistry.AuthConfig{
		"https://index.docker.io/v1/": {Username: "hub-user", Password: "hub-password"},
		"https://GHCR.IO/":            {Username: "gh-user", Password: "gh-token"},
	}

	hubCfg, ok := lookupRegistryAuth(authConfigs, "docker.io")
	require.True(t, ok)
	assert.Equal(t, "hub-user", hubCfg.Username)

	ghCfg, ok := lookupRegistryAuth(authConfigs, "ghcr.io")
	require.True(t, ok)
	assert.Equal(t, "gh-user", ghCfg.Username)
}

func TestPushDockerImages_FallsBackToDockerConfig(t *testing.T) {
	dockerConfigDir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dockerConfigDir)
	require.NoError(t, os.WriteFile(
		filepath.Join(dockerConfigDir, "config.json"),
		[]byte(`{"auths":{"registry.example.com":{"auth":"dXNlcjp0b2tlbg=="}}}`),
		0o600,
	))

	authHeaderCh := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/push") {
			http.NotFound(w, r)
			return
		}
		authHeaderCh <- r.Header.Get("X-Registry-Auth")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"status\":\"pushed\"}\n")
	}))
	t.Cleanup(server.Close)

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
		mobyClient.WithAPIVersion("1.54"),
	)
	require.NoError(t, err)
	defer func() { _ = dockerClient.Close() }()

	service := &Service{}
	require.NoError(t, service.pushDockerImages(t.Context(), dockerClient, []string{"registry.example.com/app:latest"}, io.Discard))
	assert.NotEmpty(t, <-authHeaderCh)
}

func TestDockerfileIgnoreTakesPrecedence(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{
		"build.Dockerfile":              "FROM scratch\nCOPY app /app\n",
		".dockerignore":                 "app\n",
		"build.Dockerfile.dockerignore": "omit\n",
		"app":                           "needed",
		"omit":                          "unneeded",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600))
	}
	input, err := prepareDockerBuildInput(BuildRequest{ContextDir: dir, Dockerfile: "build.Dockerfile"})
	require.NoError(t, err)
	rc, _, err := openDockerBuildContext(input.buildFilesystemInput)
	require.NoError(t, err)
	entries := readTarEntries(t, rc)
	assert.Equal(t, "needed", entries["app"].body)
	assert.NotContains(t, entries, "omit")
}
