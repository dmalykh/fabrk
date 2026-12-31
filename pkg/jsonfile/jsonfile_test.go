package jsonfile

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))

	require.NoError(t, Write(path, map[string]string{"url": "a&b"}))

	text, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "{\n  \"url\": \"a&b\"\n}\n", string(text))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left")
}

func TestWriteKeepsOldFileOnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	require.NoError(t, Write(path, 1))
	require.Error(t, Write(path, func() {}))
	text, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "1\n", string(text))
}

func TestWriteLeavesOneTempFileAtMost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	require.NoError(t, os.MkdirAll(filepath.Join(path, "full"), 0o700)) // a folder in its place makes the rename fail
	stay := filepath.Join(filepath.Dir(path), ".a.json.1")
	require.NoError(t, os.WriteFile(stay, []byte("a longer old text"), 0o600))
	leftovers.Store(path, stay) // it could not be removed

	require.Error(t, Write(path, 1))
	assert.NoFileExists(t, stay, "it was used again, and this time it could be removed")

	require.NoError(t, os.RemoveAll(path))
	require.NoError(t, os.WriteFile(stay, []byte("a longer old text"), 0o600))
	leftovers.Store(path, stay)
	require.NoError(t, Write(path, 1))
	text, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "1\n", string(text))
	assert.NoFileExists(t, stay)
}
