package file

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
)

// setup returns a registry and a folder with the projects a and b, a link to a, and the folder empty.
func setup(t *testing.T) (*Registry, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for _, name := range []string{"a", "b", "empty"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, name), 0o700))
	}
	for _, name := range []string{"a", "b"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name, "x.hcl"), nil, 0o600))
	}
	require.NoError(t, os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "link")))
	t.Chdir(root)
	return New(slog.New(slog.DiscardHandler), Config{Path: filepath.Join(root, "home", ".fabrk", "dirs.json")}), root
}

func list(t *testing.T, registry *Registry) []string {
	t.Helper()
	dirs, err := registry.List(t.Context())
	require.NoError(t, err)
	return dirs
}

func TestAddListRemove(t *testing.T) {
	registry, root := setup(t)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	assert.Empty(t, list(t, registry))

	require.NoError(t, registry.Add(t.Context(), []string{"b", a, "link"}))
	require.NoError(t, registry.Add(t.Context(), []string{"./a"}))
	assert.Equal(t, []string{b, a}, list(t, registry))

	require.NoError(t, registry.Remove(t.Context(), []string{"link"}))
	assert.Equal(t, []string{b}, list(t, registry))
	assert.ErrorContains(t, registry.Remove(t.Context(), []string{"b", "a"}), a)
	assert.Equal(t, []string{b}, list(t, registry), "all or none")
}

func TestAddAllOrNone(t *testing.T) {
	registry, _ := setup(t)
	require.ErrorIs(t, registry.Add(t.Context(), []string{"a", "empty"}), core.ErrNoProject)
	for wrong, want := range map[string]string{"empty": "empty: no .hcl files", "missing": "missing: no such directory"} {
		err := registry.Add(t.Context(), []string{"a", wrong})
		require.ErrorContains(t, err, want)
		assert.Empty(t, list(t, registry))
	}
}

func TestRemoveDeletedDir(t *testing.T) {
	registry, root := setup(t)
	require.NoError(t, registry.Add(t.Context(), []string{"a"}))
	require.NoError(t, os.RemoveAll(filepath.Join(root, "a")))
	require.NoError(t, registry.Remove(t.Context(), []string{"a"}))
	assert.Empty(t, list(t, registry))
}

func TestDamagedRegistry(t *testing.T) {
	registry, _ := setup(t)
	require.NoError(t, registry.Add(t.Context(), []string{"a"}))
	require.NoError(t, os.WriteFile(registry.cfg.Path, []byte("{"), 0o600))
	_, err := registry.List(t.Context())
	assert.ErrorContains(t, err, registry.cfg.Path)
	require.Error(t, registry.Add(t.Context(), []string{"b"}))
	text, err := os.ReadFile(registry.cfg.Path)
	require.NoError(t, err)
	assert.Equal(t, "{", string(text), "the file is not overwritten")
}
