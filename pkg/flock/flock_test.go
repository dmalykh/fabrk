package flock

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	held, err := Held(path)
	require.NoError(t, err)
	assert.False(t, held)
	assert.NoFileExists(t, path, "Held creates nothing")

	first, ok, err := Try(path)
	require.NoError(t, err)
	require.True(t, ok)
	held, err = Held(path)
	require.NoError(t, err)
	assert.True(t, held)

	second, ok, err := Try(path)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, second)

	require.NoError(t, first.Close())
	third, ok, err := Try(path)
	require.NoError(t, err)
	assert.True(t, ok)
	require.NoError(t, third.Close())
}

func TestTryError(t *testing.T) {
	_, ok, err := Try(filepath.Join(t.TempDir(), "missing", "lock"))
	assert.Error(t, err)
	assert.False(t, ok)
}
