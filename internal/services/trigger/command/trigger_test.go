package command

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

func poll(t *testing.T, cfg Config, dir, command string) ([]model.Item, error) {
	t.Helper()
	cfg.Environ = append(cfg.Environ, "PATH=/usr/bin:/bin", "FABRK_VAR_x=secret")
	return New(slog.New(slog.DiscardHandler), cfg).Poll(t.Context(), model.Trigger{
		Name:     "prs",
		Command:  command,
		Dir:      dir,
		Identity: model.Identity{Name: "writer", Env: map[string]string{"GH_TOKEN": "t0ken-t0ken"}},
		ID: mock.Template(func(item model.Item, _ string) (string, error) {
			var fields struct{ URL *string }
			if err := json.Unmarshal(item.Raw, &fields); err != nil || fields.URL == nil {
				return "", assert.AnError
			}
			return *fields.URL, nil
		}),
	})
}

func ids(items []model.Item) []string {
	return lo.Map(items, func(item model.Item, _ int) string { return item.ID })
}

func TestPollFormats(t *testing.T) {
	for _, output := range []string{
		`[{"url":"a"},{"url":"b"}]`,
		`{"url":"a"}\n{"url":"b"}\n`,
		`[{"url":"a"}]\n[{"url":"b"}]`, // gh api --paginate prints one array per page
	} {
		items, err := poll(t, Config{}, t.TempDir(), "printf '"+output+"'")
		require.NoError(t, err, output)
		assert.Equal(t, []string{"a", "b"}, ids(items), output)
		assert.JSONEq(t, `{"url":"a"}`, string(items[0].Raw))
	}
}

func TestPollEmpty(t *testing.T) {
	for _, command := range []string{"true", "echo '[]'"} {
		items, err := poll(t, Config{}, t.TempDir(), command)
		require.NoError(t, err, command)
		assert.Empty(t, items)
	}
}

func TestPollFails(t *testing.T) {
	for _, command := range []string{
		`echo '[]'; exit 1`,
		`echo '<html>'`,
		`printf '{"url":"a"}\noops'`,
		`echo '[1]'`,
		`echo '{"other":"a"}'`,
		`echo '{"url":""}'`,
		`false | cat`,
	} {
		items, err := poll(t, Config{}, t.TempDir(), command)
		require.Error(t, err, command)
		assert.Nil(t, items, command)
	}
}

func TestPollErrorHasStderrWithoutToken(t *testing.T) {
	_, err := poll(t, Config{}, t.TempDir(), `echo "no network for $GH_TOKEN" >&2; exit 3`)
	assert.ErrorContains(t, err, "no network for ***")
	assert.ErrorContains(t, err, "exit status 3")
}

func TestPollRunsInTriggerDir(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "items.json"), []byte(`[{"url":"a"}]`), 0o600))
	items, err := poll(t, Config{}, dir, "cat items.json")
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, ids(items))
}

func TestPollEnvironment(t *testing.T) {
	items, err := poll(t, Config{}, t.TempDir(), `printf '{"url":"%s-%s"}' "$GH_TOKEN" "$FABRK_VAR_x"`)
	require.NoError(t, err)
	assert.Equal(t, []string{"t0ken-t0ken-"}, ids(items))
}

func TestPollTimeout(t *testing.T) {
	dir := t.TempDir()
	started := time.Now()
	_, err := poll(t, Config{Timeout: 100 * time.Millisecond}, dir, `(sleep 1; touch late) & sleep 60`)
	require.ErrorContains(t, err, "100ms")
	assert.Less(t, time.Since(started), 900*time.Millisecond)

	time.Sleep(1200*time.Millisecond - time.Since(started))
	assert.NoFileExists(t, filepath.Join(dir, "late"), "the whole process group is stopped")
}
