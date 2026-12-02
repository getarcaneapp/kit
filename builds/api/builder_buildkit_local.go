package api

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/parser"

	"kit.getarcane.app"
	"kit.getarcane.app/builds/types"
)

func requiresDirectLocalBuildkitSession(req types.BuildRequest) (bool, error) {
	if strings.TrimSpace(req.DockerfileInline) != "" {
		return dockerfileRequiresDirectBuildkitSession(req.DockerfileInline)
	}

	contextDir := filepath.Clean(strings.TrimSpace(req.ContextDir))
	dockerfilePath := cmp.Or(strings.TrimSpace(req.Dockerfile), "Dockerfile")
	fullDockerfilePath := kit.Ternary(filepath.IsAbs(dockerfilePath), dockerfilePath, filepath.Join(contextDir, dockerfilePath))

	return requiresDirectLocalBuildkitSessionForInput(buildFilesystemInput{
		fullDockerfilePath: fullDockerfilePath,
	})
}

func requiresDirectLocalBuildkitSessionForInput(fsInput buildFilesystemInput) (bool, error) {
	if fsInput.dockerfileInline != "" {
		return dockerfileRequiresDirectBuildkitSession(fsInput.dockerfileInline)
	}

	raw, err := os.ReadFile(fsInput.fullDockerfilePath)
	if err != nil {
		return false, fmt.Errorf("failed to read Dockerfile: %w", err)
	}

	return dockerfileRequiresDirectBuildkitSession(string(raw))
}

// dockerfileRequiresDirectBuildkitSession reports whether the Dockerfile
// declares a syntax frontend or uses BuildKit-only instruction flags that the
// Docker Engine build API does not accept.
func dockerfileRequiresDirectBuildkitSession(contents string) (bool, error) {
	if _, _, _, ok := parser.DetectSyntax([]byte(contents)); ok {
		return true, nil
	}

	result, err := parser.Parse(strings.NewReader(contents))
	if err != nil {
		return false, fmt.Errorf("failed to parse Dockerfile: %w", err)
	}

	for _, node := range result.AST.Children {
		switch strings.ToLower(node.Value) {
		case "run":
			for _, flag := range node.Flags {
				name, _, _ := strings.Cut(flag, "=")
				if name == "--mount" || name == "--network" || name == "--security" {
					return true, nil
				}
			}
		case "copy", "add":
			for _, flag := range node.Flags {
				name, _, _ := strings.Cut(flag, "=")
				if name == "--link" {
					return true, nil
				}
			}
		}
	}

	return false, nil
}
