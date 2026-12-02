package updater

import (
	"cmp"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	dockerauthconfig "github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/client"

	"kit.getarcane.app/updater/refs"
	"kit.getarcane.app/updater/registry"
)

type (
	// DockerClient is the built-in DockerClientProvider: it lazily opens one client, health-checks it
	// after a short quiet window, and reconnects after the daemon goes away. Construct one with
	// NewDockerClientProvider.
	DockerClient struct {
		client   atomic.Pointer[client.Client]
		options  []client.Opt
		lastPing atomic.Int64
	}

	defaultImagePuller struct {
		dockerClientProvider DockerClientProvider
		logger               *slog.Logger
	}

	defaultRegistryDigestResolver struct {
		httpClient *http.Client
		logger     *slog.Logger
	}
)

const dockerClientPingTTL = 2 * time.Second

// NewDockerClientProvider returns a provider for the local Docker environment plus options. The caller
// owns it and should Close it, unless New built it, in which case Service.Close does.
func NewDockerClientProvider(options ...client.Opt) *DockerClient {
	return &DockerClient{options: append([]client.Opt{client.FromEnv}, options...)}
}

// NewImagePuller returns an image puller backed by Docker's ImagePull API.
func NewImagePuller(provider DockerClientProvider) ImagePuller {
	return defaultImagePuller{dockerClientProvider: cmp.Or[DockerClientProvider](provider, NewDockerClientProvider())}
}

// NewRegistryDigestResolver returns a registry HTTP digest resolver.
func NewRegistryDigestResolver() RegistryDigestResolver {
	return defaultRegistryDigestResolver{}
}

// DockerClient returns a live Docker client, opening or reopening one as
// needed. It implements DockerClientProvider.
func (p *DockerClient) DockerClient(ctx context.Context) (*client.Client, error) {
	if p == nil {
		return nil, ErrDockerClientProviderRequired
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("ping docker daemon: %w", err)
		}
	}
	if dockerClient := p.client.Load(); dockerClient != nil {
		if last := p.lastPing.Load(); last > 0 && time.Since(time.Unix(0, last)) < dockerClientPingTTL {
			return dockerClient, nil
		}
		if _, err := dockerClient.Ping(ctx, client.PingOptions{}); err != nil {
			if ctx != nil && ctx.Err() != nil {
				return nil, fmt.Errorf("ping docker daemon: %w", err)
			}
			var closeErr error
			if p.client.CompareAndSwap(dockerClient, nil) {
				p.lastPing.Store(0)
				closeErr = dockerClient.Close()
			}
			return nil, fmt.Errorf("ping docker daemon: %w", errors.Join(err, closeErr))
		}
		p.lastPing.Store(time.Now().UnixNano())
		return dockerClient, nil
	}

	dockerClient, err := client.New(p.options...)
	if err != nil {
		return nil, err
	}
	if _, err = dockerClient.Ping(ctx, client.PingOptions{}); err != nil {
		return nil, fmt.Errorf("ping docker daemon: %w", errors.Join(err, dockerClient.Close()))
	}
	if p.client.CompareAndSwap(nil, dockerClient) {
		p.lastPing.Store(time.Now().UnixNano())
		return dockerClient, nil
	}
	winner := p.client.Load()
	if closeErr := dockerClient.Close(); closeErr != nil {
		return nil, fmt.Errorf("close unused docker client: %w", closeErr)
	}
	if winner == nil {
		return p.DockerClient(ctx)
	}
	return winner, nil
}

// Close shuts down the Docker client, if one is open. It is safe to call more
// than once, and a later DockerClient call opens a fresh connection.
func (p *DockerClient) Close() error {
	if p == nil {
		return nil
	}
	p.lastPing.Store(0)
	dockerClient := p.client.Swap(nil)
	if dockerClient == nil {
		return nil
	}
	return dockerClient.Close()
}

func (p defaultImagePuller) PullImage(ctx context.Context, imageRef string, progress io.Writer) error {
	dockerClient, err := p.dockerClientProvider.DockerClient(ctx)
	if err != nil {
		return fmt.Errorf("docker connect: %w", err)
	}
	if dockerClient == nil {
		return ErrNilDockerClient
	}
	authConfig, ok, err := defaultDockerConfigRegistryAuthConfig(ctx, p.logger, imageRef)
	if err != nil {
		return fmt.Errorf("registry auth: %w", err)
	}
	pullOptions, err := func() (client.ImagePullOptions, error) {
		if !ok {
			return client.ImagePullOptions{}, nil
		}
		registryAuth, encodeErr := dockerauthconfig.Encode(authConfig)
		if encodeErr != nil {
			return client.ImagePullOptions{}, fmt.Errorf("registry auth: encode registry auth: %w", encodeErr)
		}
		return client.ImagePullOptions{
			RegistryAuth: registryAuth,
			// Retry anonymously when the registry rejects the credentials.
			PrivilegeFunc: func(context.Context) (string, error) { return "", nil },
		}, nil
	}()
	if err != nil {
		return err
	}
	resp, err := dockerClient.ImagePull(ctx, imageRef, pullOptions)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Close() }()

	for msg, err := range resp.JSONMessages(ctx) {
		if err != nil {
			return err
		}
		if msg.Error != nil {
			return fmt.Errorf("pull %s: %w", imageRef, msg.Error)
		}
		if progress == nil || progress == io.Discard {
			continue
		}
		if writeErr := json.MarshalWrite(progress, msg); writeErr != nil {
			_ = resp.Close()
			return fmt.Errorf("write pull progress: %w", writeErr)
		}
		if _, writeErr := io.WriteString(progress, "\n"); writeErr != nil {
			_ = resp.Close()
			return fmt.Errorf("terminate pull progress: %w", writeErr)
		}
	}
	return nil
}

func (r defaultRegistryDigestResolver) ImageDigest(ctx context.Context, imageRef string) (string, error) {
	req, err := defaultRegistryRequest(ctx, r.logger, imageRef, r.httpClient)
	if err != nil {
		return "", err
	}
	return registry.FetchDigest(ctx, req)
}

func defaultRegistryRequest(ctx context.Context, logger *slog.Logger, imageRef string, httpClient *http.Client) (registry.Request, error) {
	parsed, err := refs.NormalizeReference(imageRef)
	if err != nil {
		return registry.Request{}, err
	}
	// With no usable credential this is the zero AuthConfig, which registry treats as anonymous.
	authConfig, _, err := defaultDockerConfigRegistryAuthConfig(ctx, logger, imageRef)
	if err != nil {
		return registry.Request{}, fmt.Errorf("registry auth: %w", err)
	}
	return registry.Request{
		Credential: &authn.AuthConfig{
			Username:      authConfig.Username,
			Password:      authConfig.Password,
			IdentityToken: authConfig.IdentityToken,
			RegistryToken: authConfig.RegistryToken,
		},
		HTTPClient: httpClient,
		Host:       parsed.RegistryHost,
		Repository: parsed.Repository,
		Tag:        parsed.Tag,
	}, nil
}
