package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/docker/cli/cli/config"
	configtypes "github.com/docker/cli/cli/config/types"
	buildkit "github.com/moby/buildkit/client"
	"github.com/moby/buildkit/session"
	"github.com/moby/buildkit/session/auth/authprovider"
	dockerregistry "github.com/moby/moby/api/types/registry"

	"kit.getarcane.app"
	dockerutils "kit.getarcane.app/builds/pkg/docker"
	"kit.getarcane.app/builds/types"
	"kit.getarcane.app/utils"
)

type (
	Service struct {
		settings             types.SettingsProvider
		dockerClientProvider types.DockerClientProvider
		registryAuthProvider types.RegistryAuthProvider
		logger               *slog.Logger
		providers            map[string]buildProvider
	}
)

const (
	defaultBuildTimeout = 30 * time.Minute
)

// NewService constructs a build service. SettingsProvider and DockerClientProvider
// are required; RegistryAuthProvider and Logger are optional.
func NewService(cfg Config) (*Service, error) {
	if cfg.SettingsProvider == nil {
		return nil, &types.BuildSettingsProviderUnavailableError{}
	}
	if cfg.DockerClientProvider == nil {
		return nil, &types.BuildDockerServiceUnavailableError{}
	}
	return &Service{
		settings:             cfg.SettingsProvider,
		dockerClientProvider: cfg.DockerClientProvider,
		registryAuthProvider: cfg.RegistryAuthProvider,
		logger:               cmp.Or(cfg.Logger, slog.Default()),
		providers: map[string]buildProvider{
			"depot": &depotBuildKitProvider{settings: cfg.SettingsProvider},
		},
	}, nil
}

func (b *Service) BuildImage(ctx context.Context, req types.BuildRequest, progressWriter io.Writer, _ string) (*types.BuildResult, error) {
	if strings.TrimSpace(req.ContextDir) == "" {
		return nil, &types.BuildContextDirRequiredError{}
	}

	settings := b.settings.BuildSettings()
	providerName := cmp.Or(strings.ToLower(strings.TrimSpace(req.Provider)), strings.ToLower(strings.TrimSpace(settings.BuildProvider)), "local")
	provider, known := b.providers[providerName]
	if providerName != "local" && !known {
		return nil, fmt.Errorf("unknown build provider: %s", providerName)
	}

	buildCtx, cancel := context.WithTimeout(ctx, kit.Ternary(settings.BuildTimeoutSecs > 0, time.Duration(settings.BuildTimeoutSecs)*time.Second, defaultBuildTimeout))
	defer cancel()

	progressWriter = cmp.Or(progressWriter, io.Discard)

	// keep: req is a by-value copy; a full 22-field BuildRequest literal reads worse
	req.Tags = utils.NormalizeSet(req.Tags)
	req.Platforms = kit.TrimNonEmpty(req.Platforms)
	req.Push = req.Push || (!req.Load && providerName == "depot")
	req.Load = req.Load || (!req.Push && providerName != "depot")

	err := validateBuildRequest(req, providerName)
	if err != nil {
		return nil, err
	}

	fsInput, err := prepareBuildFilesystemInput(req)
	if err != nil {
		return nil, err
	}

	buildSvc := b.withCachedRegistryAuth()

	if providerName == "local" {
		requiresDirectBuildkitSession, requiresErr := requiresDirectLocalBuildkitSessionForInput(fsInput)
		if requiresErr != nil {
			return nil, requiresErr
		}
		if !requiresDirectBuildkitSession {
			return buildSvc.buildWithDocker(buildCtx, req, fsInput, progressWriter)
		}

		dockerClient, clientErr := buildSvc.dockerClientProvider.GetClient(buildCtx)
		if clientErr != nil {
			return nil, fmt.Errorf("failed to connect to Docker: %w", clientErr)
		}

		bk, bkErr := buildkit.New(buildCtx, "", dockerutils.ClientOpts(dockerClient)...)
		if bkErr != nil {
			return nil, fmt.Errorf("failed to connect to Docker BuildKit: %w", bkErr)
		}

		waitCtx, waitCancel := context.WithTimeout(buildCtx, 30*time.Second)
		waitErr := bk.Wait(waitCtx)
		waitCancel()
		if waitErr != nil {
			_ = bk.Close()
			return nil, fmt.Errorf("failed to wait for Docker BuildKit: %w", waitErr)
		}

		return buildSvc.buildWithBuildkitSession(buildCtx, req, fsInput, progressWriter, providerName, &buildSession{
			Client: bk,
			Close: func(_ error) error {
				return bk.Close()
			},
		})
	}

	providerSession, err := provider.NewSession(buildCtx, req)
	if err != nil {
		return nil, err
	}

	return buildSvc.buildWithBuildkitSession(buildCtx, req, fsInput, progressWriter, providerName, providerSession)
}

func (b *Service) withCachedRegistryAuth() *Service {
	if b.registryAuthProvider == nil {
		return b
	}
	return &Service{
		settings:             b.settings,
		dockerClientProvider: b.dockerClientProvider,
		registryAuthProvider: cacheRegistryAuthProvider(b.registryAuthProvider),
		logger:               b.logger,
		providers:            b.providers,
	}
}

func (b *Service) buildWithBuildkitSession(
	ctx context.Context,
	req types.BuildRequest,
	fsInput buildFilesystemInput,
	progressWriter io.Writer,
	providerName string,
	bkSession *buildSession,
) (*types.BuildResult, error) {
	var buildErr error
	defer func() {
		if cerr := bkSession.Close(buildErr); cerr != nil {
			b.logger.WarnContext(ctx, "build session close error", "provider", providerName, "error", cerr)
		}
	}()

	solveOpt, waitLoad, cleanupSolveOpt, err := b.buildSolveOptWithFS(ctx, req, fsInput, providerName)
	if err != nil {
		buildErr = err
		return nil, err
	}
	defer cleanupSolveOpt()

	statusCh := make(chan *buildkit.SolveStatus, 16)
	streamErrCh := make(chan error, 1)
	go func() {
		streamErrCh <- streamSolveStatus(ctx, statusCh, progressWriter)
	}()

	resp, err := bkSession.Client.Solve(ctx, nil, solveOpt, statusCh)
	if streamErr := <-streamErrCh; streamErr != nil && !errors.Is(streamErr, context.Canceled) {
		b.logger.WarnContext(ctx, "build progress stream error", "provider", providerName, "error", streamErr)
	}
	if err != nil {
		err = wrapBuildkitSolveError(err, providerName)
		buildErr = err
		return nil, err
	}

	if waitLoad != nil {
		if loadErr := waitLoad(); loadErr != nil {
			buildErr = loadErr
			return nil, loadErr
		}
	}

	if providerName == "local" && req.Push {
		dockerClient, dockerClientErr := b.dockerClientProvider.GetClient(ctx)
		if dockerClientErr != nil {
			buildErr = dockerClientErr
			return nil, dockerClientErr
		}
		if pushErr := b.pushDockerImages(ctx, dockerClient, req.Tags, progressWriter); pushErr != nil {
			buildErr = pushErr
			return nil, pushErr
		}
	}

	return &types.BuildResult{
		Provider: providerName,
		Tags:     req.Tags,
		Digest:   kit.FromPtr(resp).ExporterResponse["containerimage.digest"],
	}, nil
}

func wrapBuildkitSolveError(err error, providerName string) error {
	if err == nil {
		return nil
	}

	if strings.Contains(err.Error(), `exporter "docker" could not be found`) {
		return &types.BuildKitDockerExporterError{ProviderName: providerName, Err: err}
	}

	if strings.Contains(err.Error(), `exporter "image" could not be found`) {
		return &types.BuildKitImageExporterError{ProviderName: providerName, Err: err}
	}

	return err
}

func (b *Service) dockerAuthProvider() session.Attachable {
	return authprovider.NewDockerAuthProvider(authprovider.DockerAuthProviderConfig{
		AuthConfigProvider: buildkitAuthConfigProvider(
			authprovider.LoadAuthConfig(config.LoadDefaultConfigFile(os.Stderr)),
			b.registryAuthProvider,
			b.logger,
		),
	})
}

func (b *Service) loadRegistryAuthConfigs(ctx context.Context, progressWriter io.Writer, action string) map[string]dockerregistry.AuthConfig {
	if b.registryAuthProvider == nil {
		return nil
	}
	authConfigs, err := b.registryAuthProvider.GetAllRegistryAuthConfigs(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(progressWriter, "registry auth unavailable for "+action)
		return nil
	}
	return authConfigs
}

func trimLabels(raw map[string]string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	labels := make(map[string]string, len(raw))
	for key, val := range raw {
		if k := strings.TrimSpace(key); k != "" {
			labels[k] = val
		}
	}
	return kit.Ternary(len(labels) == 0, nil, labels)
}

func buildkitAuthConfigProvider(
	defaultProvider authprovider.AuthConfigProvider,
	registryAuthProvider types.RegistryAuthProvider,
	logger *slog.Logger,
) authprovider.AuthConfigProvider {
	log := cmp.Or(logger, slog.Default())
	cachedProvider := cacheRegistryAuthProvider(registryAuthProvider)
	return func(ctx context.Context, host string, scope []string, cacheCheck authprovider.ExpireCachedAuthCheck) (configtypes.AuthConfig, error) {
		if cachedProvider != nil {
			authConfigs, err := cachedProvider.GetAllRegistryAuthConfigs(ctx)
			if err != nil {
				log.WarnContext(ctx, "failed to resolve build registry auth from database, falling back to docker config", "registry", host, "error", err)
			} else if registryCfg, ok := lookupRegistryAuth(authConfigs, host); ok {
				return configtypes.AuthConfig{
					Username:      registryCfg.Username,
					Password:      registryCfg.Password,
					Auth:          registryCfg.Auth,
					ServerAddress: kit.Ternary(strings.TrimSpace(registryCfg.ServerAddress) == "", host, registryCfg.ServerAddress),
					IdentityToken: registryCfg.IdentityToken,
					RegistryToken: registryCfg.RegistryToken,
				}, nil
			}
		}

		return defaultProvider(ctx, host, scope, cacheCheck)
	}
}
