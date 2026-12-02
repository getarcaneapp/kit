//go:build unix

package api

import (
	"archive/tar"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenDockerBuildContext_DoesNotBlockOnFIFO(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(contextDir, "pipe"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "app.txt"), []byte("hello\n"), 0o644))

	type result struct {
		entries map[string]tarEntry
		err     error
	}
	done := make(chan result, 1)
	go func() {
		rc, _, err := openDockerBuildContext(buildFilesystemInput{
			contextDir:           contextDir,
			relDockerfile:        ".arcane.inline.Dockerfile",
			dockerfileInline:     "FROM alpine:3.20\n",
			dockerfileOutsideCtx: true,
		})
		if err != nil {
			done <- result{err: err}
			return
		}
		defer func() { _ = rc.Close() }()

		entries := map[string]tarEntry{}
		tr := tar.NewReader(rc)
		for {
			hdr, nextErr := tr.Next()
			if errors.Is(nextErr, io.EOF) {
				done <- result{entries: entries}
				return
			}
			if nextErr != nil {
				done <- result{err: nextErr}
				return
			}
			body, readErr := io.ReadAll(tr)
			if readErr != nil {
				done <- result{err: readErr}
				return
			}
			entries[strings.TrimSuffix(hdr.Name, "/")] = tarEntry{header: hdr, body: string(body)}
		}
	}()

	select {
	case got := <-done:
		require.NoError(t, got.err)
		assert.Equal(t, "hello\n", got.entries["app.txt"].body)
	case <-time.After(5 * time.Second):
		t.Fatal("streaming build context blocked on a FIFO")
	}
}

func TestOpenDockerBuildContext_StreamsReadOnlyDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	contextDir := t.TempDir()
	readOnly := filepath.Join(contextDir, "ro")
	require.NoError(t, os.MkdirAll(filepath.Join(readOnly, "nested"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(readOnly, "nested", "app.txt"), []byte("hello\n"), 0o644))
	require.NoError(t, os.Chmod(filepath.Join(readOnly, "nested"), 0o555))
	require.NoError(t, os.Chmod(readOnly, 0o555))
	t.Cleanup(func() {
		_ = os.Chmod(readOnly, 0o755)
		_ = os.Chmod(filepath.Join(readOnly, "nested"), 0o755)
	})

	rc, _, err := openDockerBuildContext(buildFilesystemInput{
		contextDir:           contextDir,
		relDockerfile:        ".arcane.inline.Dockerfile",
		dockerfileInline:     "FROM alpine:3.20\n",
		dockerfileOutsideCtx: true,
	})
	require.NoError(t, err)

	entries := readTarEntries(t, rc)
	assert.Equal(t, "hello\n", entries["ro/nested/app.txt"].body)
	for _, sub := range []string{"ro", "ro/nested"} {
		require.Contains(t, entries, sub)
		assert.Equal(t, os.FileMode(0o555), os.FileMode(entries[sub].header.Mode).Perm(), sub)
	}
}

func TestOpenDockerBuildContext_StreamsReincludedSymlink(t *testing.T) {
	contextDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(contextDir, "logs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, "app.txt"), []byte("hello\n"), 0o644))
	require.NoError(t, os.Symlink("../app.txt", filepath.Join(contextDir, "logs", "current")))
	require.NoError(t, os.WriteFile(filepath.Join(contextDir, ".dockerignore"), []byte("logs\n!logs/current\n"), 0o644))

	rc, _, err := openDockerBuildContext(buildFilesystemInput{
		contextDir:           contextDir,
		relDockerfile:        ".arcane.inline.Dockerfile",
		dockerfileInline:     "FROM alpine:3.20\n",
		dockerfileOutsideCtx: true,
	})
	require.NoError(t, err)

	entries := readTarEntries(t, rc)
	require.Contains(t, entries, "logs/current")
	assert.Equal(t, byte(tar.TypeSymlink), entries["logs/current"].header.Typeflag)
	assert.Equal(t, "../app.txt", entries["logs/current"].header.Linkname)
}
