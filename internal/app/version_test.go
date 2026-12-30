package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/testing/mock"
)

func TestVersionName(t *testing.T) {
	for version, want := range map[string]string{
		"v0.11.0":                                     "v0.11.0",
		"v0.10.1-0.20261230120000-48315deda897":       "dev 48315de",
		"v0.10.1-0.20261230120000-48315deda897+dirty": "dev 48315de",
		"v0.11.0+dirty":                               "dev",
		"(devel)":                                     "dev",
		"":                                            "dev",
	} {
		assert.Equal(t, want, VersionName(version), version)
	}
}

func TestNewer(t *testing.T) {
	for _, test := range []struct{ version, latest, want string }{
		{"v0.9.0", "v0.10.0", "v0.10.0"},
		{"v0.10.0", "v0.10.0", ""},
		{"v0.11.0", "v0.10.0", ""},
	} {
		newer, err := Newer(t.Context(), &mock.Releases{Version: test.latest}, test.version)
		require.NoError(t, err)
		assert.Equal(t, test.want, newer, test.version)
	}
	broken := &mock.Releases{Err: errors.New("offline")}
	_, err := Newer(t.Context(), broken, "v0.9.0")
	require.ErrorContains(t, err, "offline")
	for _, version := range []string{"(devel)", "v0.10.1-0.20261230120000-48315deda897"} {
		_, err = Newer(t.Context(), broken, version)
		require.NoError(t, err, "a development build asks nobody")
	}
}

func TestUpgradeCommand(t *testing.T) {
	dir := t.TempDir()
	cellar := filepath.Join(dir, "Cellar", "fabrk", "0.10.0", "bin")
	require.NoError(t, os.MkdirAll(cellar, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cellar, "fabrk"), nil, 0o600))
	link := filepath.Join(dir, "fabrk")
	require.NoError(t, os.Symlink(filepath.Join(cellar, "fabrk"), link))
	assert.Contains(t, UpgradeCommand(link), "brew upgrade fabrk")
	assert.Contains(t, UpgradeCommand("/home/me/go/bin/fabrk"), "go install")
}
