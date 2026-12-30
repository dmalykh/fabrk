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

func newTrigger(t *testing.T) (*Trigger, model.Trigger) {
	t.Helper()
	return New(slog.New(slog.DiscardHandler), Config{Folder: "data"}), model.Trigger{Name: "tasks", Dir: t.TempDir()}
}

func add(t *testing.T, trigger *Trigger, src model.Trigger, title string) string {
	t.Helper()
	id, err := trigger.AddTask(t.Context(), src, title)
	require.NoError(t, err)
	return id
}

func titles(t *testing.T, trigger *Trigger, src model.Trigger) []string {
	t.Helper()
	items, err := trigger.Poll(t.Context(), src)
	require.NoError(t, err)
	return lo.Map(items, func(item model.Item, _ int) string { return item.Title() })
}

func TestAddPollRemove(t *testing.T) {
	trigger, src := newTrigger(t)
	assert.Empty(t, titles(t, trigger, src), "no folder yet")

	const text = "  Fix `whoami` $(id) \"login\" <b>\nand its tests "
	first := add(t, trigger, src, text)
	second := add(t, trigger, src, "Second")
	assert.NotEqual(t, first, second)

	items, err := trigger.Poll(t.Context(), src)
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
	assert.Empty(t, titles(t, trigger, other), "each trigger has its own")
	require.ErrorIs(t, trigger.RemoveTask(t.Context(), other, first), core.ErrTaskNotFound)

	require.NoError(t, trigger.RemoveTask(t.Context(), src, first))
	assert.Equal(t, []string{"Second"}, titles(t, trigger, src))
	require.ErrorIs(t, trigger.RemoveTask(t.Context(), src, first), core.ErrTaskNotFound)
}

func TestAddRefusesNothing(t *testing.T) {
	trigger, src := newTrigger(t)
	_, err := trigger.AddTask(t.Context(), src, " \n")
	require.ErrorIs(t, err, core.ErrEmptyTask)
	assert.Empty(t, titles(t, trigger, src))
}

func TestRemoveStaysInItsFolder(t *testing.T) {
	trigger, src := newTrigger(t)
	add(t, trigger, src, "One")
	outside := filepath.Join(src.Dir, "data", "keep.json")
	require.NoError(t, os.WriteFile(outside, []byte("{}"), 0o600))
	require.ErrorIs(t, trigger.RemoveTask(t.Context(), src, "../keep"), core.ErrTaskNotFound)
	assert.FileExists(t, outside)
}

func TestOnlyTheOwnerCanRead(t *testing.T) {
	trigger, src := newTrigger(t)
	id := add(t, trigger, src, "One")
	file, err := os.Stat(trigger.file(src, id))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), file.Mode().Perm())
	folder, err := os.Stat(trigger.folder(src))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), folder.Mode().Perm())
}

func TestDamagedTaskFailsThePoll(t *testing.T) {
	trigger, src := newTrigger(t)
	id := add(t, trigger, src, "One")
	require.NoError(t, os.WriteFile(trigger.file(src, id), []byte("{"), 0o600))
	_, err := trigger.Poll(t.Context(), src)
	assert.ErrorContains(t, err, id)
}

func TestOwnID(t *testing.T) {
	trigger, src := newTrigger(t)
	id := add(t, trigger, src, "One")
	src.ID = mock.Template(func(item model.Item, _ string) (string, error) { return "my-" + item.Title(), nil })
	items, err := trigger.Poll(t.Context(), src)
	require.NoError(t, err)
	assert.Equal(t, "my-One", items[0].ID)
	assert.Equal(t, id, items[0].Name, "people still see what they need to remove it")
	src.ID = mock.Text("")
	_, err = trigger.Poll(t.Context(), src)
	require.Error(t, err)
}

func TestNoSettings(t *testing.T) {
	trigger, _ := newTrigger(t)
	require.NoError(t, trigger.Check(json.RawMessage(`{}`)))
	assert.ErrorContains(t, trigger.Check(json.RawMessage(`{"query":"x"}`)), "query")
}
