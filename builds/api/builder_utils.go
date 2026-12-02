package api

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"kit.getarcane.app"
	"kit.getarcane.app/builds/types"
	"kit.getarcane.app/utils"
)

func validateBuildRequest(req types.BuildRequest, providerName string) error {
	rawContextDir := strings.TrimSpace(req.ContextDir)
	if rawContextDir == "" {
		return &types.BuildContextDirRequiredError{}
	}

	contextDir := filepath.Clean(rawContextDir)
	contextInfo, err := os.Stat(contextDir)
	if err != nil {
		return fmt.Errorf("build context not found: %w", err)
	}
	if !contextInfo.IsDir() {
		return fmt.Errorf("build context is not a directory: %s", contextDir)
	}

	if strings.TrimSpace(req.Dockerfile) != "" && strings.TrimSpace(req.DockerfileInline) != "" {
		return &types.DockerfileAndInlineMutuallyExclusiveError{}
	}

	if providerName == "depot" && !req.Push {
		return &types.DepotBuildPushRequiredError{}
	}

	unsupported := make([]string, 0, 5)
	switch providerName {
	case "local":
		if utils.HasNonEmpty(req.CacheTo) {
			unsupported = append(unsupported, "cacheTo")
		}
		if utils.HasNonEmpty(req.Entitlements) {
			unsupported = append(unsupported, "entitlements")
		}
		if req.Privileged {
			unsupported = append(unsupported, "privileged")
		}
		if utils.CountNonEmpty(req.Platforms) > 1 {
			unsupported = append(unsupported, "platforms")
		}
	case "depot":
		if strings.TrimSpace(req.Network) != "" {
			unsupported = append(unsupported, "network")
		}
		if strings.TrimSpace(req.Isolation) != "" {
			unsupported = append(unsupported, "isolation")
		}
		if req.ShmSize > 0 {
			unsupported = append(unsupported, "shmSize")
		}
		if len(req.Ulimits) > 0 {
			unsupported = append(unsupported, "ulimits")
		}
		if utils.HasNonEmpty(req.ExtraHosts) {
			unsupported = append(unsupported, "extraHosts")
		}
	}
	slices.Sort(unsupported)

	if len(unsupported) > 0 {
		return fmt.Errorf("unsupported build options for provider %s: %s", providerName, strings.Join(unsupported, ", "))
	}

	if len(req.Tags) == 0 && (req.Push || req.Load) {
		return &types.BuildTagsRequiredError{}
	}

	if strings.TrimSpace(req.DockerfileInline) != "" {
		return nil
	}
	dockerfilePath := cmp.Or(strings.TrimSpace(req.Dockerfile), "Dockerfile")
	fullDockerfilePath := kit.Ternary(filepath.IsAbs(dockerfilePath), dockerfilePath, filepath.Join(contextDir, dockerfilePath))
	dockerfileInfo, err := os.Stat(fullDockerfilePath)
	if err != nil {
		return fmt.Errorf("dockerfile not found: %w", err)
	}
	if dockerfileInfo.IsDir() {
		return fmt.Errorf("dockerfile path is a directory: %s", fullDockerfilePath)
	}

	return nil
}
