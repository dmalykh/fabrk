package manual

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

func newSource(t *testing.T) (*Source, model.Source) {
	t.Helper()
	return New(slog.New(slog.DiscardHandler), Config{Folder: "data"}), model.Source{Name: "tasks", Dir: t.TempDir()}
}

func add(t *testing.T, source *Source, src model.Source, title string) string {
	t.Helper()
	id, err := source.AddTask(t.Context(), src, title)
	require.NoError(t, err)
	return id
}

func titles(t *testing.T, source *Source, src model.Source) []string {
	t.Helper()
	items, err := source.Poll(t.Context(), src)
	require.NoError(t, err)
	return lo.Map(items, func(item model.Item, _ int) string { return item.Title() })
}

func TestAddPollRemove(t *testing.T) {
	source, src := newSource(t)
	assert.Empty(t, titles(t, source, src), "no folder yet")

	const text = "  Fix `whoami` $(id) \"login\" <b>\nand its tests "
	first := add(t, source, src, text)
	second := add(t, source, src, "Second")
	assert.NotEqual(t, first, second)

	items, err := source.Poll(t.Context(), src)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, first, items[0].ID, "the oldest first")
	assert.Equal(t, first, items[0].Name)
	assert.Equal(t, "task", items[0].Type)
	fields := map[string]any{}
	require.NoError(t, json.Unmarshal(items[0].Raw, &fields))
	assert.Equal(t, "Fix `whoami` $(id) \"login\" <b>\nand its tests", fields["title"])
	assert.Equal(t, first, fields["id"])
	assert.NotEmpty(t, fields["created"])

	other := src
	other.Name = "others"
	assert.Empty(t, titles(t, source, other), "each source has its own")
	require.ErrorIs(t, source.RemoveTask(t.Context(), other, first), core.ErrTaskNotFound)

	require.NoError(t, source.RemoveTask(t.Context(), src, first))
	assert.Equal(t, []string{"Second"}, titles(t, source, src))
	require.ErrorIs(t, source.RemoveTask(t.Context(), src, first), core.ErrTaskNotFound)
}

func TestAddRefusesNothing(t *testing.T) {
	source, src := newSource(t)
	_, err := source.AddTask(t.Context(), src, " \n")
	require.ErrorIs(t, err, core.ErrEmptyTask)
	assert.Empty(t, titles(t, source, src))
}

func TestRemoveStaysInItsFolder(t *testing.T) {
	source, src := newSource(t)
	add(t, source, src, "One")
	outside := filepath.Join(src.Dir, "data", "keep.json")
	require.NoError(t, os.WriteFile(outside, []byte("{}"), 0o600))
	require.ErrorIs(t, source.RemoveTask(t.Context(), src, "../keep"), core.ErrTaskNotFound)
	assert.FileExists(t, outside)
}

func TestOnlyTheOwnerCanRead(t *testing.T) {
	source, src := newSource(t)
	id := add(t, source, src, "One")
	file, err := os.Stat(source.file(src, id))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), file.Mode().Perm())
	folder, err := os.Stat(source.folder(src))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), folder.Mode().Perm())
}

func TestDamagedTaskFailsThePoll(t *testing.T) {
	source, src := newSource(t)
	id := add(t, source, src, "One")
	require.NoError(t, os.WriteFile(source.file(src, id), []byte("{"), 0o600))
	_, err := source.Poll(t.Context(), src)
	assert.ErrorContains(t, err, id)
}

func TestOwnID(t *testing.T) {
	source, src := newSource(t)
	id := add(t, source, src, "One")
	src.ID = mock.Template(func(item model.Item, _ string) (string, error) { return "my-" + item.Title(), nil })
	items, err := source.Poll(t.Context(), src)
	require.NoError(t, err)
	assert.Equal(t, "my-One", items[0].ID)
	assert.Equal(t, id, items[0].Name, "people still see what they need to remove it")
	src.ID = mock.Text("")
	_, err = source.Poll(t.Context(), src)
	require.Error(t, err)
}

func TestNoSettings(t *testing.T) {
	source, _ := newSource(t)
	require.NoError(t, source.Check(json.RawMessage(`{}`)))
	assert.ErrorContains(t, source.Check(json.RawMessage(`{"query":"x"}`)), "query")
}
