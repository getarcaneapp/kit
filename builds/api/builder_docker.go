package api

import (
	"archive/tar"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/containerd/platforms"
	"github.com/docker/cli/cli/config"
	"github.com/docker/go-units"
	"github.com/moby/buildkit/session"
	"github.com/moby/go-archive"
	mobyBuild "github.com/moby/moby/api/types/build"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"
	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
	"github.com/opencontainers/image-spec/specs-go/v1"

	"kit.getarcane.app"
	buildDocker "kit.getarcane.app/builds/pkg/docker"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
)

type (
	dockerBuildInput struct {
		buildArgs   map[string]*string
		labels      map[string]string
		platform    string
		networkMode string
		isolation   string
		cacheFrom   []string
		ulimits     []*mobyContainer.Ulimit
		extraHosts  []string
		buildFilesystemInput
		shmSize    int64
		noCache    bool
		pullParent bool
	}

	buildFilesystemInput struct {
		contextDir           string
		fullDockerfilePath   string
		relDockerfile        string
		dockerfileInline     string
		dockerignorePatterns []string
		dockerfileOutsideCtx bool
		dockerignoreLoaded   bool
	}
)

func parseUlimits(values map[string]string) ([]*mobyContainer.Ulimit, error) {
	if len(values) == 0 {
		return nil, nil
	}

	out := make([]*mobyContainer.Ulimit, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		spec := strings.TrimSpace(name)
		raw := strings.TrimSpace(values[name])
		if spec == "" || raw == "" {
			continue
		}

		ulimit, err := units.ParseUlimit(spec + "=" + raw)
		if err != nil {
			return nil, fmt.Errorf("invalid ulimit %q: %w", spec+"="+raw, err)
		}
		out = append(out, ulimit)
	}

	if len(out) == 0 {
		return nil, nil
	}

	return out, nil
}

func prepareBuildFilesystemInput(req BuildRequest) (buildFilesystemInput, error) {
	rawContextDir := strings.TrimSpace(req.ContextDir)
	if rawContextDir == "" {
		return buildFilesystemInput{}, &BuildContextDirRequiredError{}
	}
	contextDir := filepath.Clean(rawContextDir)

	if strings.TrimSpace(req.DockerfileInline) != "" {
		return buildFilesystemInput{
			contextDir:           contextDir,
			relDockerfile:        ".arcane.inline.Dockerfile",
			dockerfileOutsideCtx: true,
			dockerfileInline:     req.DockerfileInline,
		}, nil
	}

	dockerfilePath := cmp.Or(strings.TrimSpace(req.Dockerfile), "Dockerfile")
	fullDockerfilePath := kit.Ternary(filepath.IsAbs(dockerfilePath), dockerfilePath, filepath.Join(contextDir, dockerfilePath))

	relDockerfile, relErr := filepath.Rel(contextDir, fullDockerfilePath)
	var (
		dockerfileOutsideCtx bool
		dockerignorePatterns []string
		dockerignoreLoaded   bool
	)
	if relErr != nil || !filepath.IsLocal(relDockerfile) {
		dockerfileOutsideCtx = true
	} else {
		var err error
		dockerignorePatterns, err = readDockerignore(contextDir, fullDockerfilePath)
		if err != nil {
			return buildFilesystemInput{}, err
		}
		dockerignoreLoaded = true
		dockerfileOutsideCtx, err = dockerfileExcludedByPatterns(dockerignorePatterns, relDockerfile)
		if err != nil {
			return buildFilesystemInput{}, err
		}
	}

	return buildFilesystemInput{
		contextDir:           contextDir,
		fullDockerfilePath:   fullDockerfilePath,
		relDockerfile:        kit.Ternary(dockerfileOutsideCtx, filepath.Base(fullDockerfilePath), filepath.ToSlash(relDockerfile)),
		dockerignorePatterns: dockerignorePatterns,
		dockerfileOutsideCtx: dockerfileOutsideCtx,
		dockerignoreLoaded:   dockerignoreLoaded,
	}, nil
}

func prepareDockerBuildInput(req BuildRequest) (dockerBuildInput, error) {
	fsInput, err := prepareBuildFilesystemInput(req)
	if err != nil {
		return dockerBuildInput{}, err
	}
	return prepareDockerBuildInputWithFS(req, fsInput)
}

func prepareDockerBuildInputWithFS(req BuildRequest, fsInput buildFilesystemInput) (dockerBuildInput, error) {
	if len(req.Platforms) > 1 {
		return dockerBuildInput{}, &DockerBuildMultiPlatformUnsupportedError{}
	}

	ulimits, err := parseUlimits(req.Ulimits)
	if err != nil {
		return dockerBuildInput{}, err
	}

	buildArgs := map[string]*string{}
	for key, val := range req.BuildArgs {
		buildArgs[key] = new(val)
	}

	cacheFrom := kit.TrimNonEmpty(req.CacheFrom)
	extraHosts := kit.TrimNonEmpty(req.ExtraHosts)

	return dockerBuildInput{
		buildFilesystemInput: fsInput,
		platform: func() string {
			if len(req.Platforms) == 0 {
				return ""
			}
			return strings.TrimSpace(req.Platforms[0])
		}(),
		buildArgs:   buildArgs,
		labels:      trimLabels(req.Labels),
		cacheFrom:   kit.Ternary(len(cacheFrom) == 0, nil, cacheFrom),
		noCache:     req.NoCache,
		pullParent:  req.Pull,
		networkMode: strings.TrimSpace(req.Network),
		isolation:   strings.TrimSpace(req.Isolation),
		shmSize:     req.ShmSize,
		ulimits:     ulimits,
		extraHosts:  kit.Ternary(len(extraHosts) == 0, nil, extraHosts),
	}, nil
}

func readStagedDockerfile(input buildFilesystemInput) (string, []byte, os.FileMode, error) {
	if input.dockerfileInline != "" {
		return filepath.ToSlash(input.relDockerfile), []byte(input.dockerfileInline), 0o600, nil
	}

	const stagedDockerfile = ".arcane.external.Dockerfile"
	dockerfileInfo, err := os.Stat(input.fullDockerfilePath)
	if err != nil {
		return "", nil, 0, fmt.Errorf("failed to stat Dockerfile: %w", err)
	}
	data, err := os.ReadFile(input.fullDockerfilePath)
	if err != nil {
		return "", nil, 0, fmt.Errorf("failed to read Dockerfile: %w", err)
	}
	return stagedDockerfile, data, dockerfileInfo.Mode(), nil
}

// openDockerBuildContext streams the build context tar directly from
// input.contextDir, injecting an inline or outside-context Dockerfile into the
// tar stream without copying the context directory to disk.
func openDockerBuildContext(input buildFilesystemInput) (io.ReadCloser, string, error) {
	excludes := input.dockerignorePatterns
	if !input.dockerignoreLoaded {
		var err error
		excludes, err = readDockerignore(input.contextDir, input.fullDockerfilePath)
		if err != nil {
			return nil, "", fmt.Errorf("failed to create build context: %w", err)
		}
	}

	buildContext, err := archive.TarWithOptions(input.contextDir, &archive.TarOptions{ExcludePatterns: excludes})
	if err != nil {
		return nil, "", fmt.Errorf("failed to create build context: %w", err)
	}

	if input.dockerfileInline == "" && !input.dockerfileOutsideCtx {
		return buildContext, input.relDockerfile, nil
	}

	dockerfileName, dockerfileData, dockerfileMode, err := readStagedDockerfile(input)
	if err != nil {
		_ = buildContext.Close()
		return nil, "", err
	}

	now := time.Now()
	wrapped := archive.ReplaceFileTarWrapper(buildContext, map[string]archive.TarModifierFunc{
		dockerfileName: func(_ string, _ *tar.Header, _ io.Reader) (*tar.Header, []byte, error) {
			return &tar.Header{
				Name:       dockerfileName,
				Mode:       int64(dockerfileMode.Perm()),
				ModTime:    now,
				Typeflag:   tar.TypeReg,
				AccessTime: now,
				ChangeTime: now,
			}, dockerfileData, nil
		},
	})
	return wrapped, dockerfileName, nil
}

// stageDockerfile writes the inline Dockerfile, or a copy of the one outside
// the context, into dir and returns its name there.
func stageDockerfile(input buildFilesystemInput, dir string) (string, error) {
	name, data, mode, err := readStagedDockerfile(input)
	if err != nil {
		return "", err
	}
	if writeErr := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), data, mode); writeErr != nil {
		return "", fmt.Errorf("failed to stage Dockerfile: %w", writeErr)
	}
	return name, nil
}

func isPodman(ctx context.Context, dockerClient *mobyClient.Client) bool {
	version, err := dockerClient.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
	return err == nil && compat.DetectEngineCompatibility(version, mobySystem.Info{}).Name == "podman"
}

func (b *Service) performDockerBuild(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	buildContext io.Reader,
	buildOpts mobyClient.ImageBuildOptions,
	progressWriter io.Writer,
) (digest string, retErr error) {
	if !isPodman(ctx, dockerClient) {
		buildSession, err := session.NewSession(ctx, "")
		if err != nil {
			return "", err
		}
		buildSession.Allow(b.dockerAuthProvider())
		// keep: buildOpts is a by-value copy; SessionID only known after session creation
		buildOpts.SessionID = buildSession.ID()

		sessionCtx, cancelSession := context.WithCancel(ctx)
		sessionErrCh := make(chan error, 1)
		go func() {
			sessionErrCh <- buildSession.Run(sessionCtx, buildDocker.SessionDialer(dockerClient))
		}()
		defer func() {
			cancelSession()
			closeErr := buildSession.Close()
			sessionErr := <-sessionErrCh
			if errors.Is(sessionErr, context.Canceled) {
				sessionErr = nil
			}
			retErr = errors.Join(retErr, closeErr, sessionErr)
		}()
	}

	resp, err := dockerClient.ImageBuild(ctx, buildContext, buildOpts)
	if err != nil {
		return "", err
	}

	digest, renderErr := renderDockerBuildStream(ctx, resp.Body, progressWriter)
	return digest, errors.Join(renderErr, resp.Body.Close())
}

func (b *Service) pushDockerImages(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	tags []string,
	progressWriter io.Writer,
) error {
	authConfigs := b.loadRegistryAuthConfigs(ctx, progressWriter, "push")
	dockerConfig, _ := config.Load(strings.TrimSpace(os.Getenv(config.EnvOverrideConfigDir)))
	for _, tag := range tags {
		if strings.TrimSpace(tag) == "" {
			continue
		}
		pushResp, pushErr := dockerClient.ImagePush(ctx, tag, mobyClient.ImagePushOptions{
			RegistryAuth: func() string {
				authHeader, authErr := registryAuthHeaderForImage(authConfigs, dockerConfig, tag)
				if authErr != nil {
					_, _ = fmt.Fprintln(progressWriter, "registry auth unavailable for "+tag)
					return ""
				}
				return authHeader
			}(),
		})
		if pushErr != nil {
			return pushErr
		}
		if err := docker.RenderJSONMessageStream(pushResp, progressWriter); err != nil {
			_ = pushResp.Close()
			return err
		}
		_ = pushResp.Close()
	}
	return nil
}

func buildDockerImageOptions(
	req BuildRequest,
	input dockerBuildInput,
	dockerfileForBuild string,
	authConfigs map[string]mobyRegistry.AuthConfig,
) (mobyClient.ImageBuildOptions, error) {
	platformSpecs, parseErr := func() ([]v1.Platform, error) {
		if input.platform == "" {
			return nil, nil
		}
		platform, err := platforms.Parse(input.platform)
		if err != nil {
			return nil, err
		}
		return []v1.Platform{platform}, nil
	}()
	if parseErr != nil {
		return mobyClient.ImageBuildOptions{}, parseErr
	}

	return mobyClient.ImageBuildOptions{
		Version:     mobyBuild.BuilderBuildKit,
		Tags:        req.Tags,
		Dockerfile:  dockerfileForBuild,
		Remove:      true,
		ForceRemove: true,
		Target:      strings.TrimSpace(req.Target),
		BuildArgs:   input.buildArgs,
		Labels:      input.labels,
		CacheFrom:   input.cacheFrom,
		NoCache:     input.noCache,
		PullParent:  input.pullParent,
		NetworkMode: input.networkMode,
		Isolation:   mobyContainer.Isolation(input.isolation),
		ShmSize:     input.shmSize,
		Ulimits:     input.ulimits,
		ExtraHosts:  input.extraHosts,
		AuthConfigs: kit.Ternary(len(authConfigs) == 0, nil, authConfigs),
		Platforms:   platformSpecs,
	}, nil
}

func (b *Service) buildWithDocker(ctx context.Context, req BuildRequest, fsInput buildFilesystemInput, progressWriter io.Writer) (*BuildResult, error) {
	dockerClient, err := b.dockerClientProvider.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	input, err := prepareDockerBuildInputWithFS(req, fsInput)
	if err != nil {
		return nil, err
	}

	buildContext, dockerfileForBuild, err := openDockerBuildContext(input.buildFilesystemInput)
	if err != nil {
		return nil, err
	}
	defer func() { _ = buildContext.Close() }()

	buildOpts, buildOptsErr := buildDockerImageOptions(req, input, dockerfileForBuild, b.loadRegistryAuthConfigs(ctx, progressWriter, "build"))
	if buildOptsErr != nil {
		return nil, buildOptsErr
	}

	digest, err := b.performDockerBuild(ctx, dockerClient, buildContext, buildOpts, progressWriter)
	if err != nil {
		return nil, err
	}

	if req.Push {
		err = b.pushDockerImages(ctx, dockerClient, req.Tags, progressWriter)
		if err != nil {
			return nil, err
		}
	}

	return &BuildResult{
		Provider: "local",
		Digest:   digest,
		Tags:     req.Tags,
	}, nil
}

func readDockerignore(contextDir, dockerfile string) ([]string, error) {
	if dockerfile != "" {
		patterns, err := readIgnoreFile(dockerfile + ".dockerignore")
		if !errors.Is(err, fs.ErrNotExist) {
			return patterns, err
		}
	}
	patterns, err := readIgnoreFile(filepath.Join(contextDir, ".dockerignore"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return patterns, err
}

func readIgnoreFile(name string) ([]string, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", filepath.Base(name), err)
	}
	defer func() { _ = file.Close() }()

	patterns, err := ignorefile.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read .dockerignore: %w", err)
	}

	return patterns, nil
}

func dockerfileExcludedByPatterns(patterns []string, dockerfilePath string) (bool, error) {
	if len(patterns) == 0 {
		return false, nil
	}

	matcher, err := patternmatcher.New(patterns)
	if err != nil {
		return false, fmt.Errorf("invalid .dockerignore: %w", err)
	}

	relDockerfile := filepath.ToSlash(filepath.Clean(dockerfilePath))
	if relDockerfile == "." || relDockerfile == "" {
		return false, nil
	}

	excluded, err := matcher.MatchesOrParentMatches(relDockerfile)
	if err != nil {
		return false, fmt.Errorf("failed to evaluate .dockerignore for Dockerfile: %w", err)
	}

	return excluded, nil
}

func dockerfileExcludedByDockerignore(contextDir, dockerfilePath string) (bool, error) {
	patterns, err := readDockerignore(contextDir, filepath.Join(contextDir, dockerfilePath))
	if err != nil {
		return false, err
	}
	return dockerfileExcludedByPatterns(patterns, dockerfilePath)
}
