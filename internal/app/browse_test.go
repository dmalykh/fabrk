package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBrowser puts a program in front of the one that opens links.
func fakeBrowser(t *testing.T, script string) (called func() string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nprintf '%s|' \"$@\" >> "+log+"\n"+script+"\n"), 0o755)) //nolint:gosec // it must run
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	return func() string {
		text, _ := os.ReadFile(log) //nolint:gosec // its own file
		return string(text)
	}
}

func TestBrowse(t *testing.T) {
	called := fakeBrowser(t, "")
	require.NoError(t, Browse(t.Context(), "https://example.com/a?b=1&c=$(x)"))
	assert.Equal(t, "https://example.com/a?b=1&c=$(x)|", called())

	for _, link := range []string{"", "file:///etc/passwd", "-a Calculator", "javascript:alert(1)", "https://", "example.com"} {
		assert.Error(t, Browse(t.Context(), link), link)
	}
	assert.Equal(t, "https://example.com/a?b=1&c=$(x)|", called(), "only links to the web are opened")
}

func TestBrowseFails(t *testing.T) {
	fakeBrowser(t, "exit 3")
	assert.ErrorContains(t, Browse(t.Context(), "https://example.com/a"), "https://example.com/a", "so it can be copied")
}
