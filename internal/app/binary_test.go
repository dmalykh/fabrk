package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBinary(t *testing.T) {
	dir := t.TempDir()
	install := func(name, text string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700))
	}
	link := filepath.Join(dir, "fabrk") // as Homebrew does it
	install("1", "#!/bin/sh\n")
	require.NoError(t, os.Symlink("1", link))
	binary := NewBinary(link)
	look := func() (bool, string) { return binary.Look(t.Context()) }
	unchanged := func() {
		t.Helper()
		replaced, problem := look()
		assert.False(t, replaced)
		assert.Empty(t, problem)
	}
	unchanged()

	require.NoError(t, os.Remove(link))
	unchanged() // an upgrade can need a moment
	binary.missing = time.Now().Add(-time.Hour)
	_, problem := look()
	assert.Contains(t, problem, "is gone")

	install("2", "#!/bin/sh\nexit 3\n")
	require.NoError(t, os.Symlink("2", link))
	unchanged() // it can still grow
	for range 2 {
		replaced, problem := look()
		assert.False(t, replaced)
		assert.Contains(t, problem, "does not work, the old one goes on: exit status 3")
	}

	install("3", "#!/bin/sh\n")
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink("3", link))
	unchanged()
	replaced, problem := look()
	assert.True(t, replaced)
	assert.Empty(t, problem)
}
