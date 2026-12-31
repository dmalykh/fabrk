// Package examples checks the example configurations.
package examples

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/internal/services/config/hcl"
)

func TestExamplesLoad(t *testing.T) {
	files, err := filepath.Glob("*/fabrk.hcl")
	require.NoError(t, err)
	require.Len(t, files, 7)
	for _, file := range files {
		logger := slog.New(slog.DiscardHandler)
		loader := hcl.New(logger, app.Drivers(logger, nil), app.ChannelDrivers(logger, nil), hcl.Config{Environ: []string{"HOME=/home/me", "FABRK_VAR_writer_token=w", "FABRK_VAR_reviewer_token=r", "FABRK_VAR_deepinfra_key=d", "FABRK_VAR_claude_token=c", "FABRK_VAR_slack_token=s"}})
		cfg, err := loader.Load(t.Context(), filepath.Dir(file))
		require.NoError(t, err)
		assert.NotEmpty(t, cfg.Rules)
	}
}

func TestEpics(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	loader := hcl.New(logger, app.Drivers(logger, nil), app.ChannelDrivers(logger, nil), hcl.Config{Environ: []string{"HOME=/home/me", "FABRK_VAR_writer_token=w"}})
	cfg, err := loader.Load(t.Context(), "epics")
	require.NoError(t, err)
	implement := cfg.Rules[0]
	for name, test := range map[string]struct {
		changes map[string]any
		want    bool
	}{
		"nobody has it, the bot has the epic": {nil, true},
		"only the issue is the bot's":         {map[string]any{"assignees": []string{"BOT"}, "parent_assignees": []string{}}, true},
		"a step for a person":                 {map[string]any{"assignees": []string{"ann"}}, false},
		"the epic is somebody else's":         {map[string]any{"parent_assignees": []string{"ann"}}, false},
		"nobody has anything":                 {map[string]any{"parent_assignees": []string{}}, false},
		"the epic itself":                     {map[string]any{"assignees": []string{"BOT"}, "sub_issues": 3}, false},
		"it is blocked":                       {map[string]any{"blocked_by": []string{"u"}}, false},
		"it is not its turn":                  {map[string]any{"open_before": []string{"u"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			fields := lo.Assign(map[string]any{
				"assignees": []string{}, "parent_assignees": []string{"BOT"}, "sub_issues": 0, "blocked_by": []string{}, "open_before": []string{},
			}, test.changes)
			raw, err := json.Marshal(fields)
			require.NoError(t, err)
			got, err := implement.When.Match(model.Item{ID: "x", Raw: raw})
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}
