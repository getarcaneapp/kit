package updater

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"

	"kit.getarcane.app/updater/internal/compose"
)

func TestDockerComposeProjectUpdaterEndsFlagsBeforeServices(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake docker binary is a shell script")
	}
	binDir := t.TempDir()
	argsFile := filepath.Join(binDir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n"
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		writeDockerJSON(t, w, []container.Summary{{ID: "web", Labels: map[string]string{"com.docker.compose.project": "app"}}})
	})

	updater := NewDockerComposeProjectUpdater(&fakeDockerClientProvider{client: dockerClient})
	if err := updater.UpdateServices(t.Context(), "app", []string{"--build"}); err != nil {
		t.Fatalf("UpdateServices() error = %v", err)
	}

	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Fields(string(raw))
	if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != "--build" {
		t.Fatalf("docker args = %q, want \"--\" before the service names", args)
	}
}

func TestDockerComposeProjectUpdaterSelectsCompleteRunningMetadataAndTruncatesErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake docker binary is a shell script")
	}
	binDir := t.TempDir()
	workDir := t.TempDir()
	argsFile := filepath.Join(binDir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n"
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	dockerClient := newDockerClientForHandler(t, func(w http.ResponseWriter, r *http.Request) {
		writeDockerJSON(t, w, []container.Summary{
			{ID: "stale-exited", State: container.StateExited, Labels: map[string]string{"com.docker.compose.project": "app"}},
			{
				ID:    "live-web",
				State: container.StateRunning,
				Labels: map[string]string{
					"com.docker.compose.project":    "app",
					compose.WorkingDirLabelKey:      workDir,
					compose.ConfigFilesLabelKey:     filepath.Join(workDir, "compose.yaml"),
					compose.EnvironmentFileLabelKey: filepath.Join(workDir, ".env"),
				},
			},
		})
	})

	updater := NewDockerComposeProjectUpdater(&fakeDockerClientProvider{client: dockerClient})
	if err := updater.UpdateServices(t.Context(), "app", []string{"web"}); err != nil {
		t.Fatalf("UpdateServices() error = %v", err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	want := []string{
		"compose",
		"--project-name=app",
		"--project-directory=" + workDir,
		"--file=" + filepath.Join(workDir, "compose.yaml"),
		"--env-file=" + filepath.Join(workDir, ".env"),
		"up", "-d", "--no-deps", "--force-recreate", "--", "web",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("docker args = %#v, want %#v", args, want)
	}

	failScript := "#!/bin/sh\nprintf '%5000s\\n' x | tr ' ' a\nexit 1\n"
	if err = os.WriteFile(filepath.Join(binDir, "docker"), []byte(failScript), 0o755); err != nil {
		t.Fatal(err)
	}
	err = updater.UpdateServices(t.Context(), "app", []string{"web"})
	if err == nil || !strings.Contains(err.Error(), "(truncated)") {
		t.Fatalf("UpdateServices() error = %v, want truncated failure output", err)
	}
}
