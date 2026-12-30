package file

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return New(slog.New(slog.DiscardHandler), Config{Dir: filepath.Join(t.TempDir(), ".fabrk")})
}

func TestLoadMissing(t *testing.T) {
	store := newStore(t)
	state, err := store.Load(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, state.Entries)
	assert.NotNil(t, state.LastEnd)
	assert.NotNil(t, state.Handled)
	report, err := store.LoadReport(t.Context())
	require.NoError(t, err)
	assert.Zero(t, report)
	assert.NoDirExists(t, store.cfg.Dir, "reading creates nothing")
}

func TestLoadDamaged(t *testing.T) {
	for _, text := range []string{"{", ""} {
		store := newStore(t)
		require.NoError(t, os.Mkdir(store.cfg.Dir, 0o700))
		path := filepath.Join(store.cfg.Dir, "state.json")
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		_, err := store.Load(t.Context())
		require.ErrorIs(t, err, core.ErrStateDamaged)
		assert.ErrorContains(t, err, path)
	}
}

func TestSaveLoad(t *testing.T) {
	store := newStore(t)
	at := time.Date(2026, 12, 23, 10, 0, 0, 5, time.UTC)
	want := model.State{
		Entries: map[string]map[string]model.Entry{"review": {"a": {
			Done: []string{"k1", "k2"}, Key: "k3", KeySince: at, Failures: 2, RetryAt: at, Finished: 3,
			Stuck: "failed", StuckOnMax: true, DoneAt: at, TimedOut: true, Unclear: true,
		}}},
		LastEnd: map[string]time.Time{"a": at},
		Handled: map[string]bool{"r1": true},
		Skipped: map[string]model.Skip{"b": {Name: "b#1", Since: at}}, Paused: at, Usage: []model.Spent{{At: at, Rule: "r", Amount: 1.5}}, Usual: map[string]float64{"r": 1.5},
	}
	require.NoError(t, store.Save(t.Context(), want))
	got, err := store.Load(t.Context())
	require.NoError(t, err)
	assert.Equal(t, want, got)

	dir, err := os.Stat(store.cfg.Dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), dir.Mode().Perm())
	entries, err := os.ReadDir(store.cfg.Dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	info, err := entries[0].Info()
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
}

func TestAppend(t *testing.T) {
	store := newStore(t)
	require.NoError(t, store.Append(t.Context(), model.Event{Type: model.EventStart, Item: "a", Rule: "review"}))
	require.NoError(t, store.Append(t.Context(), model.Event{Type: model.EventEnd, Item: "a", Reason: "exit 0"}))

	text, err := os.ReadFile(filepath.Join(store.cfg.Dir, "events.jsonl"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	require.Len(t, lines, 2)
	var event model.Event
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &event))
	assert.Equal(t, "exit 0", event.Reason)
}

func TestReport(t *testing.T) {
	store := newStore(t)
	want := model.Report{
		Time: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), ConfigError: "x", MaxParallel: 3,
		Triggers: []model.TriggerReport{{Name: "prs", ItemIDs: []string{"a"}, Rules: []string{"review"}}},
		Verdicts: []model.Verdict{{Rule: "review", ItemID: "a", State: model.VerdictWaits, Why: "b < 1 && c"}},
		Active:   []model.Run{{ID: "r1", Item: json.RawMessage(`{"n":1}`)}},
	}
	require.NoError(t, store.SaveReport(t.Context(), want))

	var group sync.WaitGroup
	group.Go(func() {
		for range 50 {
			assert.NoError(t, store.SaveReport(t.Context(), want))
		}
	})
	for range 50 {
		got, err := store.LoadReport(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want.Verdicts, got.Verdicts)
		assert.JSONEq(t, `{"n":1}`, string(got.Active[0].Item))
	}
	group.Wait()
}

func TestRequests(t *testing.T) {
	store := newStore(t)
	none, err := store.TakeRequests(t.Context())
	require.NoError(t, err)
	assert.Empty(t, none)

	want := []model.Request{{Rule: "review", ItemID: "a"}, {Rule: "fix", ItemID: "b"}}
	for _, request := range want {
		require.NoError(t, store.AddRequest(t.Context(), request))
	}
	dir := filepath.Join(store.cfg.Dir, "requests")
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 2)
	info, err := files[0].Info()
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	require.NoError(t, os.WriteFile(filepath.Join(dir, "0.json"), []byte("{"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".half.json.1"), []byte("{"), 0o600))

	got, err := store.TakeRequests(t.Context())
	require.NoError(t, err)
	assert.Equal(t, want, got, "a damaged file does not hold up the others")
	got, err = store.TakeRequests(t.Context())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.NoFileExists(t, filepath.Join(dir, "0.json"))
	assert.FileExists(t, filepath.Join(dir, ".half.json.1"), "it is still being written")
}

func TestHistoryReadsOnlyNew(t *testing.T) {
	store := newStore(t)
	add := func(item string) { require.NoError(t, store.Append(t.Context(), model.Event{Item: item})) }
	read := func(offset int64) ([]string, int64) {
		events, next, err := store.History(t.Context(), offset)
		require.NoError(t, err)
		return lo.Map(events, func(event model.Event, _ int) string { return event.Item }), next
	}
	got, next := read(0)
	assert.Empty(t, got, "no file yet")
	assert.Zero(t, next)
	for _, item := range []string{"a", "b", "c"} {
		add(item)
	}
	got, next = read(0)
	assert.Equal(t, []string{"a", "b", "c"}, got)
	add("d")
	got, next = read(next)
	assert.Equal(t, []string{"d"}, got)

	path := filepath.Join(store.cfg.Dir, "events.jsonl")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	defer file.Close()
	_, err = file.WriteString(`{"Item":"half`)
	require.NoError(t, err)
	got, same := read(next)
	assert.Empty(t, got)
	assert.Equal(t, next, same)
	_, err = file.WriteString("\"}\nnot json\n")
	require.NoError(t, err)
	got, next = read(next)
	assert.Equal(t, []string{"half"}, got, "a damaged line is left out")

	require.NoError(t, os.WriteFile(path, []byte("{\"Item\":\"new\"}\n"), 0o600))
	got, again := read(next)
	assert.Equal(t, []string{"new"}, got, "a shorter file is a new one")
	assert.Less(t, again, next)
}

func TestHistoryOfALargeFile(t *testing.T) {
	store := newStore(t)
	require.NoError(t, os.Mkdir(store.cfg.Dir, 0o700))
	line := `{"Item":"` + strings.Repeat("x", 1000) + "\"}\n"
	require.NoError(t, os.WriteFile(filepath.Join(store.cfg.Dir, "events.jsonl"), []byte(strings.Repeat(line, 6000)), 0o600))
	events, next, err := store.History(t.Context(), 0)
	require.NoError(t, err)
	assert.EqualValues(t, 6000*len(line), next)
	assert.InDelta(t, maxHistory/len(line), len(events), 1)
	assert.Len(t, events[0].Item, 1000, "it starts at a full line")
}
