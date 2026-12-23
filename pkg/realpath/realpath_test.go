package realpath

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolve(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	real := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(real, 0o700))
	require.NoError(t, os.Symlink(real, filepath.Join(root, "link")))
	t.Chdir(root)

	for given, want := range map[string]string{
		real: real, "real": real, "./real/": real, "link": real, "real/../link": real,
		"link/gone": filepath.Join(real, "gone"), "a/b/c": filepath.Join(root, "a", "b", "c"),
	} {
		got, err := Resolve(given)
		require.NoError(t, err)
		assert.Equal(t, want, got, given)
	}
}
