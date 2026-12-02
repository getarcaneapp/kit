// Package registry talks to container registries through go-containerregistry
// to list tags, resolve image digests and read pull rate limits.
package registry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/types"

	"kit.getarcane.app"
	kitregistry "kit.getarcane.app/registry"
)

type (
	// RateLimitInfo contains pull quota information returned by registry headers.
	RateLimitInfo struct {
		Limit         *int   `json:"limit,omitempty"`
		Remaining     *int   `json:"remaining,omitempty"`
		Used          *int   `json:"used,omitempty"`
		WindowSeconds *int   `json:"windowSeconds,omitempty"`
		Source        string `json:"source,omitempty"`
	}

	// Request identifies the registry repository, and for digest and rate-limit lookups the tag, that a
	// Fetch function queries.
	Request struct {
		// Credential authenticates the request; nil or empty is anonymous.
		Credential *authn.AuthConfig
		// HTTPClient supplies the base transport; nil uses http.DefaultTransport.
		HTTPClient *http.Client
		// Host is the registry host; "docker.io" resolves to Docker Hub's registry.
		Host string
		// Repository is the repository path within Host.
		Repository string
		// Tag is the image tag. FetchTags ignores it.
		Tag string
	}
)

const (
	defaultRegistryHost           = "registry-1.docker.io"
	daemonProxyConnectIndicator   = "proxy" + "connect"
	registryRateLimitHeaderSource = "rate" + "limit"
)

// IsFallbackEligibleDaemonError reports whether a daemon registry error should use direct HTTP fallback.
func IsFallbackEligibleDaemonError(err error) bool {
	if err == nil {
		return false
	}

	errLower := strings.ToLower(err.Error())
	for _, blocked := range []string{
		"unauthorized", "authentication required", "no basic auth credentials", "access denied",
		"incorrect username or password", "status: 401", "status 401", "x509", "certificate", "tls",
	} {
		if strings.Contains(errLower, blocked) {
			return false
		}
	}

	for _, indicator := range []string{
		"not found", " 404 ", "status: 404", "status 404", "403 forbidden", "status: 403",
		"status 403", "administrative rules", "not implemented", "unsupported",
		"distribution disabled", "distribution api", daemonProxyConnectIndicator,
	} {
		if strings.Contains(errLower, indicator) {
			return true
		}
	}
	return false
}

// FetchRegistryRateLimit fetches registry pull rate-limit information. A registry that answers
// without rate-limit headers reports no limit: the result has nil counts and an empty Source.
func FetchRegistryRateLimit(ctx context.Context, req Request) (*RateLimitInfo, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	repo, ref, err := parseTag(req)
	if err != nil {
		return nil, err
	}
	authorized, err := transport.NewWithContext(
		requestCtx,
		repo.Registry,
		authenticator(req.Credential),
		cmp.Or(kit.FromPtr(req.HTTPClient).Transport, http.DefaultTransport),
		[]string{repo.Scope(transport.PullScope)},
	)
	if err != nil {
		return nil, fmt.Errorf("authorize registry: %w", err)
	}

	// HEAD reads the rate-limit headers without counting as a pull.
	headReq, err := http.NewRequestWithContext(requestCtx, http.MethodHead, (&url.URL{
		Scheme: repo.Scheme(),
		Host:   repo.RegistryStr(),
		Path:   "/v2/" + repo.RepositoryStr() + "/manifests/" + ref.TagStr(),
	}).String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	headReq.Header.Set("Accept", strings.Join([]string{
		string(types.OCIImageIndex),
		string(types.OCIManifestSchema1),
		string(types.DockerManifestList),
		string(types.DockerManifestSchema2),
	}, ", "))
	resp, err := (&http.Client{Transport: authorized}).Do(headReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	err = transport.CheckError(resp, http.StatusOK)
	if err != nil {
		return nil, err
	}

	limit, limitWindow := parseRateLimitHeader(resp.Header.Get("Ratelimit-Limit"))
	remaining, remainingWindow := parseRateLimitHeader(resp.Header.Get("Ratelimit-Remaining"))
	used, usedErr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Docker-Ratelimit-Used")))
	if limit == nil && remaining == nil && usedErr != nil &&
		resp.Header.Get("Ratelimit-Limit")+resp.Header.Get("Ratelimit-Remaining")+resp.Header.Get("Docker-Ratelimit-Used") != "" {
		return nil, errors.New("no registry rate limit headers found")
	}
	return &RateLimitInfo{
		Limit:         limit,
		Remaining:     remaining,
		Used:          kit.Ternary(usedErr == nil, &used, nil),
		WindowSeconds: cmp.Or(limitWindow, remainingWindow),
		Source:        cmp.Or(kit.Ternary(limit != nil || remaining != nil, registryRateLimitHeaderSource, ""), kit.Ternary(usedErr == nil, "docker", "")),
	}, nil
}

// FetchDigest fetches the manifest digest for a registry image reference.
func FetchDigest(ctx context.Context, req Request) (string, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	_, ref, err := parseTag(req)
	if err != nil {
		return "", err
	}
	options := remoteOptions(requestCtx, req)

	// HEAD does not count as a pull. Fall back to GET only when the registry
	// answered without required HEAD headers (such as Docker-Content-Digest),
	// since GET computes the digest from the manifest body.
	desc, err := remote.Head(ref, options...)
	if shouldFallbackToGet(err) && requestCtx.Err() == nil {
		var manifest *remote.Descriptor
		if manifest, err = remote.Get(ref, options...); err == nil {
			desc = &manifest.Descriptor
		}
	}
	if err != nil {
		return "", fmt.Errorf("fetch manifest digest: %w", err)
	}
	return desc.Digest.String(), nil
}

func shouldFallbackToGet(err error) bool {
	var registryErr *transport.Error
	if err == nil || errors.As(err, &registryErr) {
		return false
	}
	return strings.Contains(err.Error(), "response did not include")
}

func parseTag(req Request) (name.Repository, name.Tag, error) {
	repo, err := parseRepository(req.Host, req.Repository)
	if err != nil {
		return name.Repository{}, name.Tag{}, err
	}
	ref, err := name.NewTag(repo.Name() + ":" + strings.TrimSpace(req.Tag))
	if err != nil {
		return name.Repository{}, name.Tag{}, fmt.Errorf("parse image tag: %w", err)
	}
	return repo, ref, nil
}

func remoteOptions(ctx context.Context, req Request, extra ...remote.Option) []remote.Option {
	return append([]remote.Option{
		remote.WithContext(ctx),
		remote.WithAuth(authenticator(req.Credential)),
		remote.WithTransport(cmp.Or(kit.FromPtr(req.HTTPClient).Transport, http.DefaultTransport)),
	}, extra...)
}

func parseRepository(registryHost, repository string) (name.Repository, error) {
	registryHost = kitregistry.Normalize(registryHost)
	if registryHost == "docker.io" {
		registryHost = defaultRegistryHost
	}
	repo, err := name.NewRepository(registryHost + "/" + strings.Trim(repository, "/"))
	if err != nil {
		return name.Repository{}, fmt.Errorf("parse registry repository: %w", err)
	}
	return repo, nil
}

func authenticator(credential *authn.AuthConfig) authn.Authenticator {
	if kit.FromPtr(credential) == (authn.AuthConfig{}) {
		return authn.Anonymous
	}
	return authn.FromConfig(*credential)
}

func parseRateLimitHeader(value string) (*int, *int) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}

	first, rest, _ := strings.Cut(value, ";")
	n, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return nil, nil
	}

	var window *int
	for part := range strings.SplitSeq(rest, ";") {
		key, rawValue, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || strings.ToLower(key) != "w" {
			continue
		}
		parsed, parseErr := strconv.Atoi(strings.TrimSpace(rawValue))
		if parseErr == nil {
			window = &parsed
		}
	}
	return &n, window
}
