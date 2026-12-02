package api

import (
	"context"
	"fmt"
	"strings"
	"sync"

	ref "github.com/distribution/reference"
	"github.com/docker/cli/cli/config/configfile"
	"github.com/moby/moby/api/pkg/authconfig"
	dockerregistry "github.com/moby/moby/api/types/registry"

	"kit.getarcane.app"
	"kit.getarcane.app/registry"
)

type (
	cachedRegistryAuthProvider struct {
		provider RegistryAuthProvider
		configs  map[string]dockerregistry.AuthConfig
		err      error
		once     sync.Once
	}
)

func cacheRegistryAuthProvider(provider RegistryAuthProvider) RegistryAuthProvider {
	if provider == nil {
		return nil
	}
	if _, ok := provider.(*cachedRegistryAuthProvider); ok {
		return provider
	}
	return &cachedRegistryAuthProvider{provider: provider}
}

func (c *cachedRegistryAuthProvider) GetAllRegistryAuthConfigs(ctx context.Context) (map[string]dockerregistry.AuthConfig, error) {
	c.once.Do(func() {
		c.configs, c.err = c.provider.GetAllRegistryAuthConfigs(ctx)
	})
	return c.configs, c.err
}

func lookupRegistryAuth(authConfigs map[string]dockerregistry.AuthConfig, host string) (dockerregistry.AuthConfig, bool) {
	for _, key := range registry.LookupKeys(host) {
		if cfg, ok := authConfigs[key]; ok {
			return cfg, true
		}
	}
	normalized := registry.Normalize(host)
	if normalized == "" {
		return dockerregistry.AuthConfig{}, false
	}
	for key, cfg := range authConfigs {
		if registry.Normalize(key) == normalized {
			return cfg, true
		}
	}
	return dockerregistry.AuthConfig{}, false
}

func registryAuthHeaderForImage(authConfigs map[string]dockerregistry.AuthConfig, dockerConfig *configfile.ConfigFile, imageRef string) (string, error) {
	named, err := ref.ParseNormalizedNamed(imageRef)
	if err != nil {
		return "", err
	}
	registryHost := kit.Ternary(ref.Domain(named) == "docker.io", "index.docker.io", ref.Domain(named))

	cfg, ok := lookupRegistryAuth(authConfigs, registryHost)
	if !ok && dockerConfig != nil {
		defaultCfg, cfgErr := dockerConfig.GetAuthConfig(registryHost)
		if cfgErr != nil {
			return "", cfgErr
		}
		if defaultCfg.Username != "" || defaultCfg.Password != "" || defaultCfg.Auth != "" || defaultCfg.IdentityToken != "" || defaultCfg.RegistryToken != "" {
			cfg = dockerregistry.AuthConfig{
				Username:      defaultCfg.Username,
				Password:      defaultCfg.Password,
				Auth:          defaultCfg.Auth,
				ServerAddress: defaultCfg.ServerAddress,
				IdentityToken: defaultCfg.IdentityToken,
				RegistryToken: defaultCfg.RegistryToken,
			}
			ok = true
		}
	}
	if !ok {
		return "", nil
	}

	encoded, err := authconfig.Encode(
		dockerregistry.AuthConfig{
			Username:      cfg.Username,
			Password:      cfg.Password,
			Auth:          cfg.Auth,
			ServerAddress: kit.Ternary(strings.TrimSpace(cfg.ServerAddress) == "", registryHost, cfg.ServerAddress),
			IdentityToken: cfg.IdentityToken,
			RegistryToken: cfg.RegistryToken,
		},
	)
	if err != nil {
		return "", fmt.Errorf("encode registry auth header: %w", err)
	}
	return encoded, nil
}
