// Package examples checks the example configurations.
package examples

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/services/config/hcl"
)

func TestExamplesLoad(t *testing.T) {
	files, err := filepath.Glob("*/fabrk.hcl")
	require.NoError(t, err)
	require.Len(t, files, 6)
	for _, file := range files {
		logger := slog.New(slog.DiscardHandler)
		loader := hcl.New(logger, app.Drivers(logger, nil), app.ChannelDrivers(logger, nil), hcl.Config{Environ: []string{"HOME=/home/me", "FABRK_VAR_writer_token=w", "FABRK_VAR_reviewer_token=r", "FABRK_VAR_deepinfra_key=d", "FABRK_VAR_claude_token=c", "FABRK_VAR_slack_token=s"}})
		cfg, err := loader.Load(t.Context(), filepath.Dir(file))
		require.NoError(t, err)
		assert.NotEmpty(t, cfg.Rules)
	}
}
