package api

import (
	"cmp"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	buildkit "github.com/moby/buildkit/client"
	"github.com/moby/buildkit/session"
	"github.com/tonistiigi/fsutil"

	"kit.getarcane.app"
	"kit.getarcane.app/builds/types"
	"kit.getarcane.app/docker"
)

// parseBuildkitCacheEntries parses --cache-from/--cache-to style values.
// A value without "=" is shorthand for a registry cache ref; otherwise it is a
// CSV list of key=value attributes, so quoted fields may contain commas.
func parseBuildkitCacheEntries(values []string) ([]buildkit.CacheOptionsEntry, error) {
	entries := make([]buildkit.CacheOptionsEntry, 0, len(values))

	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}

		if !strings.Contains(raw, "=") {
			entries = append(entries, buildkit.CacheOptionsEntry{
				Type:  "registry",
				Attrs: map[string]string{"ref": raw},
			})
			continue
		}

		fields, err := csv.NewReader(strings.NewReader(raw)).Read()
		if err != nil {
			return nil, fmt.Errorf("invalid cache entry %q: %w", raw, err)
		}

		cacheType := ""
		attrs := map[string]string{}
		for _, field := range fields {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}

			key, value, ok := strings.Cut(field, "=")
			key = strings.TrimSpace(key)
			if !ok || key == "" {
				return nil, fmt.Errorf("invalid cache entry %q: field %q is not key=value", raw, field)
			}
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}

			if key == "type" {
				cacheType = value
				continue
			}

			attrs[key] = value
		}

		entries = append(entries, buildkit.CacheOptionsEntry{
			Type:  cmp.Or(cacheType, "registry"),
			Attrs: attrs,
		})
	}

	if len(entries) == 0 {
		return nil, nil
	}

	return entries, nil
}

func (b *Service) buildSolveOpt(ctx context.Context, req types.BuildRequest, providerName string) (buildkit.SolveOpt, func() error, func(), error) {
	fsInput, err := prepareBuildFilesystemInput(req)
	if err != nil {
		return buildkit.SolveOpt{}, nil, nil, err
	}
	return b.buildSolveOptWithFS(ctx, req, fsInput, providerName)
}

func (b *Service) buildSolveOptWithFS(ctx context.Context, req types.BuildRequest, fsInput buildFilesystemInput, providerName string) (buildkit.SolveOpt, func() error, func(), error) {
	if strings.TrimSpace(req.Isolation) != "" {
		return buildkit.SolveOpt{}, nil, nil, fmt.Errorf("unsupported build options for provider %s: isolation", providerName)
	}

	ulimits, err := parseUlimits(req.Ulimits)
	if err != nil {
		return buildkit.SolveOpt{}, nil, nil, err
	}

	cacheImports, err := parseBuildkitCacheEntries(req.CacheFrom)
	if err != nil {
		return buildkit.SolveOpt{}, nil, nil, err
	}
	cacheExports, err := parseBuildkitCacheEntries(req.CacheTo)
	if err != nil {
		return buildkit.SolveOpt{}, nil, nil, err
	}

	// The context is mounted as is, so BuildKit applies its .dockerignore; only
	// an inline or outside-context Dockerfile needs a directory of its own.
	dockerfileDir, dockerfileName, cleanup, err := func() (string, string, func(), error) {
		if fsInput.dockerfileInline == "" && !fsInput.dockerfileOutsideCtx {
			return filepath.Join(fsInput.contextDir, filepath.Dir(filepath.FromSlash(fsInput.relDockerfile))), path.Base(fsInput.relDockerfile), func() {}, nil
		}
		dir, mkErr := os.MkdirTemp("", "arcane-dockerfile-*")
		if mkErr != nil {
			return "", "", nil, fmt.Errorf("failed to create temporary Dockerfile directory: %w", mkErr)
		}
		name, stageErr := stageDockerfile(fsInput, dir)
		if stageErr != nil {
			_ = os.RemoveAll(dir)
			return "", "", nil, stageErr
		}
		return dir, name, func() { _ = os.RemoveAll(dir) }, nil
	}()
	if err != nil {
		return buildkit.SolveOpt{}, nil, nil, err
	}

	frontendAttrs := map[string]string{
		"filename": dockerfileName,
	}
	if strings.TrimSpace(req.Target) != "" {
		frontendAttrs["target"] = strings.TrimSpace(req.Target)
	}
	if req.NoCache {
		frontendAttrs["no-cache"] = ""
	}
	if req.Pull {
		frontendAttrs["image-resolve-mode"] = "pull"
	}
	if len(req.Platforms) > 0 {
		frontendAttrs["platform"] = strings.Join(req.Platforms, ",")
	}
	networkMode := strings.ToLower(strings.TrimSpace(req.Network))
	switch networkMode {
	case "", "default":
	default:
		frontendAttrs["force-network-mode"] = networkMode
	}
	if extraHosts := formatBuildkitExtraHosts(req.ExtraHosts); extraHosts != "" {
		frontendAttrs["add-hosts"] = extraHosts
	}
	if req.ShmSize > 0 {
		frontendAttrs["shm-size"] = strconv.FormatInt(req.ShmSize, 10)
	}
	if len(ulimits) > 0 {
		formatted := make([]string, len(ulimits))
		for i, ulimit := range ulimits {
			formatted[i] = ulimit.String()
		}
		frontendAttrs["ulimit"] = strings.Join(formatted, ",")
	}
	for key, val := range req.BuildArgs {
		frontendAttrs["build-arg:"+key] = val
	}
	for key, val := range trimLabels(req.Labels) {
		frontendAttrs["label:"+key] = val
	}

	contextMount, err := fsutil.NewFS(fsInput.contextDir)
	if err != nil {
		cleanup()
		return buildkit.SolveOpt{}, nil, nil, fmt.Errorf("failed to prepare build context mount: %w", err)
	}
	dockerfileMount, err := fsutil.NewFS(dockerfileDir)
	if err != nil {
		cleanup()
		return buildkit.SolveOpt{}, nil, nil, fmt.Errorf("failed to prepare Dockerfile mount: %w", err)
	}

	exports, waitLoad, err := b.buildSolveExports(ctx, req, providerName)
	if err != nil {
		cleanup()
		return buildkit.SolveOpt{}, nil, nil, err
	}

	cleanupAll := cleanup
	if waitLoad != nil {
		cleanupDir := cleanup
		cleanupAll = func() {
			_ = waitLoad()
			cleanupDir()
		}
	}

	entitlements := kit.TrimNonEmpty(req.Entitlements)
	if req.Privileged {
		entitlements = append(entitlements, "security.insecure")
	}
	if networkMode == "host" {
		entitlements = append(entitlements, "network.host")
	}

	return buildkit.SolveOpt{
		Exports: exports,
		LocalMounts: map[string]fsutil.FS{
			"context":    contextMount,
			"dockerfile": dockerfileMount,
		},
		Frontend:            "dockerfile.v0",
		FrontendAttrs:       frontendAttrs,
		CacheExports:        cacheExports,
		CacheImports:        cacheImports,
		Session:             []session.Attachable{b.dockerAuthProvider()},
		AllowedEntitlements: kit.Unique(entitlements),
	}, waitLoad, cleanupAll, nil
}

func (b *Service) buildSolveExports(ctx context.Context, req types.BuildRequest, providerName string) ([]buildkit.ExportEntry, func() error, error) {
	if providerName == "local" {
		if !req.Load && !req.Push {
			return nil, nil, nil
		}
		return []buildkit.ExportEntry{{
			Type:  "moby",
			Attrs: map[string]string{"name": strings.Join(req.Tags, ",")},
		}}, nil, nil
	}

	var exports []buildkit.ExportEntry
	if req.Push {
		exports = append(exports, buildkit.ExportEntry{
			Type: "image",
			Attrs: map[string]string{
				"name":           strings.Join(req.Tags, ","),
				"push":           "true",
				"oci-mediatypes": "true",
			},
		})
	}
	if !req.Load {
		return exports, nil, nil
	}

	dockerClient, clientErr := b.dockerClientProvider.GetClient(ctx)
	if clientErr != nil {
		return nil, nil, fmt.Errorf("failed to connect to Docker: %w", clientErr)
	}

	var (
		mu        sync.Mutex
		loadErrCh chan error
		pipeW     *io.PipeWriter
		waitOnce  sync.Once
		loadErr   error
	)
	waitLoad := func() error {
		waitOnce.Do(func() {
			mu.Lock()
			errCh := loadErrCh
			pw := pipeW
			mu.Unlock()
			if errCh == nil {
				return
			}
			_ = pw.Close()
			loadErr = <-errCh
		})
		return loadErr
	}

	return append(exports, buildkit.ExportEntry{
		Type:  "docker",
		Attrs: kit.Ternary(len(req.Tags) > 0, map[string]string{"name": strings.Join(req.Tags, ",")}, map[string]string{}),
		Output: func(_ map[string]string) (io.WriteCloser, error) {
			pr, pw := io.Pipe()
			errCh := make(chan error, 1)
			mu.Lock()
			pipeW = pw
			loadErrCh = errCh
			mu.Unlock()
			go func() {
				defer func() { _ = pr.Close() }()
				loadResp, imgLoadErr := dockerClient.ImageLoad(ctx, pr)
				if imgLoadErr != nil {
					errCh <- imgLoadErr
					return
				}
				defer func() { _ = loadResp.Close() }()
				errCh <- docker.RenderJSONMessageStream(loadResp, io.Discard)
			}()
			return pw, nil
		},
	}), waitLoad, nil
}

func formatBuildkitExtraHosts(raw []string) string {
	hosts := kit.TrimNonEmpty(raw)
	if len(hosts) == 0 {
		return ""
	}
	formatted := make([]string, 0, len(hosts))
	for _, entry := range hosts {
		if !strings.Contains(entry, "=") {
			if host, ip, ok := strings.Cut(entry, ":"); ok {
				entry = host + "=" + ip
			}
		}
		formatted = append(formatted, entry)
	}
	return strings.Join(formatted, ",")
}
