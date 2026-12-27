package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// look is a home folder with added projects that a loop worked on.
type look struct {
	t       *testing.T
	home    string
	monitor *Monitor
}

func newLook(t *testing.T) *look {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return &look{t: t, home: home, monitor: NewMonitor(Config{Home: home, Exe: os.Args[0], Environ: []string{"PATH=/usr/bin:/bin", "HOME=" + home}})}
}

func (l *look) project(name string, report model.Report, events ...model.Event) *App {
	l.t.Helper()
	dir := filepath.Join(l.home, name)
	require.NoError(l.t, os.Mkdir(dir, 0o700))
	write(l.t, dir, "rules.hcl", rules)
	write(l.t, dir, "secret.vars", `token = "s3cret"`)
	require.NoError(l.t, NewRegistry(l.monitor.logger, l.home).Add(l.t.Context(), []string{dir}))
	app, _, _ := openApp(l.t, dir)
	require.NoError(l.t, app.state.SaveReport(l.t.Context(), report))
	for _, event := range events {
		require.NoError(l.t, app.state.Append(l.t.Context(), event))
	}
	return app
}

func (l *look) run(app *App, id string, files map[string]string) {
	l.t.Helper()
	dir := filepath.Join(app.Dir(), dataDir, "runs", id)
	require.NoError(l.t, os.MkdirAll(dir, 0o700))
	files["run.json"] = "{}"
	for name, text := range files {
		write(l.t, dir, name, text)
	}
}

func TestLook(t *testing.T) {
	l := newLook(t)
	empty := l.monitor.Look(t.Context())
	require.NoError(t, empty.Err)
	assert.Empty(t, empty.Projects)
	assert.False(t, empty.Running)

	now := time.Now()
	good := l.project("good", model.Report{Time: now, MaxParallel: 3}, model.Event{Type: model.EventSeen, Item: "a"})
	bad := l.project("bad", model.Report{Time: now})
	write(t, filepath.Join(bad.Dir(), dataDir), "report.json", "{")

	view := l.monitor.Look(t.Context())
	require.Len(t, view.Projects, 2)
	assert.Equal(t, "good", view.Projects[0].Name)
	assert.Equal(t, good.Dir(), view.Projects[0].Dir)
	require.NoError(t, view.Projects[0].Err)
	assert.Equal(t, 3, view.Projects[0].Report.MaxParallel)
	assert.Len(t, view.Projects[0].Events, 1)
	require.Error(t, view.Projects[1].Err)

	require.NoError(t, good.state.Append(t.Context(), model.Event{Type: model.EventGone, Item: "a"}))
	assert.Len(t, l.monitor.Look(t.Context()).Projects[0].Events, 2, "the first ones stay")

	require.NoError(t, NewRegistry(l.monitor.logger, l.home).Remove(t.Context(), []string{bad.Dir()}))
	assert.Len(t, l.monitor.Look(t.Context()).Projects, 1)

	release, err := LockService(l.home)
	require.NoError(t, err)
	defer release()
	assert.True(t, l.monitor.Look(t.Context()).Running)
}

const hostile = "s3cret \x1b[31mred\x1b[0m s3\x1b[1mcret\x1b]0;title\x07"

func TestLookHidesSecrets(t *testing.T) {
	l := newLook(t)
	app := l.project("p", model.Report{
		Time: time.Now(), ConfigError: hostile, Titles: map[string]string{"a": hostile}, Types: map[string]string{"a": hostile}, Links: map[string]string{"a": hostile}, Todos: map[string]string{"a": hostile},
		Rules:    []model.RuleReport{{Name: "work", Text: model.RuleText{When: []string{hostile}, DoneWhen: []string{hostile}, Key: hostile, Workdir: hostile, Run: hostile, Stop: hostile}}},
		Sources:  []model.SourceReport{{Name: "items", Error: hostile, ItemIDs: []string{"a"}, Text: []model.Setting{{Name: "query", Text: hostile}}}},
		Verdicts: []model.Verdict{{Rule: "work", ItemID: "a", Name: hostile, Key: hostile, Why: hostile, Missing: []string{hostile}}, {Rule: "work", ItemID: hostile}},
		Active:   []model.Run{{ID: "r1", ItemID: "b", ItemName: hostile, Command: hostile, Item: json.RawMessage(`{"title":"gone s3cret"}`)}},
	}, model.Event{Type: model.EventReason, Item: "a", Name: hostile, Key: hostile, Reason: hostile})
	l.run(app, "r1", map[string]string{"stdout": hostile + "\n\tnext\r\nold\rnew\n"})

	project := l.monitor.Look(t.Context()).Projects[0]
	const clean = "*** red ***"
	report := project.Report
	verdict, run, event := report.Verdicts[0], report.Active[0], project.Events[0]
	for name, got := range map[string]string{
		"configuration error": report.ConfigError, "title": report.Titles["a"], "type": report.Types["a"], "link": report.Links["a"], "what to do": report.Todos["a"], "when": report.Rules[0].Text.When[0], "done when": report.Rules[0].Text.DoneWhen[0],
		"rule key": report.Rules[0].Text.Key, "workdir": report.Rules[0].Text.Workdir, "command of a rule": report.Rules[0].Text.Run, "stop": report.Rules[0].Text.Stop, "source error": report.Sources[0].Error, "source": report.Sources[0].Text[0].Text,
		"name": verdict.Name, "key": verdict.Key, "why": verdict.Why, "missing": verdict.Missing[0], "run": run.ItemName, "command": run.Command,
		"event name": event.Name, "event key": event.Key, "event reason": event.Reason, "id as a name": report.Verdicts[1].Name,
	} {
		assert.Equal(t, clean, got, name)
	}
	assert.Equal(t, "gone ***", report.Titles["b"], "an item that left its source still has a title")
	assert.Empty(t, run.Item)

	text, err := l.monitor.Tail(t.Context(), project.Dir, "r1")
	require.NoError(t, err)
	assert.Equal(t, clean+"\n    next\nnew\n", text)
	_, err = l.monitor.Tail(t.Context(), project.Dir, "r2")
	require.Error(t, err)
}

func TestTailCutsNoSecretInHalf(t *testing.T) {
	l := newLook(t)
	app := l.project("p", model.Report{Time: time.Now()})
	for shift := range 7 {
		l.run(app, "r1", map[string]string{"stdout": strings.Repeat("s3cret-", tailLimit/7+100) + strings.Repeat("x", shift), "stderr": "problem"})
		text, err := l.monitor.Tail(t.Context(), app.Dir(), "r1")
		require.NoError(t, err)
		assert.Empty(t, strings.Trim(strings.TrimSuffix(text, "\n--- stderr ---\nproblem"), "*-x"), shift)
	}
}

func TestLookKeepsSecretsOfBrokenConfig(t *testing.T) {
	l := newLook(t)
	report := model.Report{Time: time.Now(), ConfigLoaded: time.Now(), Titles: map[string]string{"a": "s3cret"}}
	app := l.project("p", report)
	assert.Equal(t, "***", l.monitor.Look(t.Context()).Projects[0].Report.Titles["a"])
	write(t, app.Dir(), "rules.hcl", "x = 1")
	report.ConfigError = "x"
	require.NoError(t, app.state.SaveReport(t.Context(), report))
	assert.Equal(t, "***", l.monitor.Look(t.Context()).Projects[0].Report.Titles["a"])
}

func TestLookLoadsOnlyChangedConfig(t *testing.T) {
	l := newLook(t)
	report := model.Report{Time: time.Now(), ConfigLoaded: time.Now()}
	app := l.project("p", report)
	write(t, app.Dir(), "more.hcl", "variable \"slow\" {\n  command = \"echo x >> loads; echo y\"\n}\n")
	loads := func() int {
		text, _ := os.ReadFile(filepath.Join(app.Dir(), "loads"))
		return strings.Count(string(text), "x")
	}
	l.monitor.Look(t.Context())
	l.monitor.Look(t.Context())
	require.Equal(t, 1, loads(), "a variable can run a command")
	report.ConfigLoaded = report.ConfigLoaded.Add(time.Second)
	require.NoError(t, app.state.SaveReport(t.Context(), report))
	l.monitor.Look(t.Context())
	assert.Equal(t, 2, loads())
}

func TestMonitorRetry(t *testing.T) {
	l := newLook(t)
	app := l.project("p", model.Report{})
	require.NoError(t, l.monitor.Retry(t.Context(), app.Dir(), "work", "a"))
	got, err := app.state.TakeRequests(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Request{{Rule: "work", ItemID: "a"}}, got)
}

// fresh is a monitor that never saw a correct configuration.
func (l *look) fresh() *Monitor { return NewMonitor(l.monitor.cfg) }

func TestBrokenConfigShowsNoSecret(t *testing.T) {
	for name, text := range map[string]string{"syntax": "rule {{", "unknown": rules + "\nx = 1", "no value": "variable \"gone\" {\n  sensitive = true\n}\n" + rules} {
		t.Run(name, func(t *testing.T) {
			l := newLook(t)
			app := l.project("p", model.Report{Time: time.Now(), Titles: map[string]string{"a": "has s3cret"}})
			l.run(app, "r1", map[string]string{"stdout": "token s3cret"})
			write(t, app.Dir(), "rules.hcl", text)
			monitor := l.fresh()
			project := monitor.Look(t.Context()).Projects[0]
			assert.Equal(t, "has ***", project.Report.Titles["a"])
			assert.Contains(t, project.Problem, "rules.hcl", "it says what is wrong")
			got, err := monitor.Tail(t.Context(), app.Dir(), "r1")
			assert.Empty(t, got)
			require.ErrorContains(t, err, "which texts are secret")
			require.ErrorContains(t, err, "rules.hcl")

			write(t, app.Dir(), "rules.hcl", rules)
			monitor.projects[app.Dir()].retry = time.Time{}
			assert.Empty(t, monitor.Look(t.Context()).Projects[0].Problem)
			got, err = monitor.Tail(t.Context(), app.Dir(), "r1")
			require.NoError(t, err)
			assert.Equal(t, "token ***", got)
		})
	}
}

func TestLookShowsProblemsOfTheService(t *testing.T) {
	l := newLook(t)
	app := l.project("p", model.Report{})
	require.NoError(t, SaveProblems(l.home, map[string]string{app.Dir(): "x: s3cret\nbad"}))
	assert.Empty(t, l.monitor.Look(t.Context()).Projects[0].Problem, "no service, so this is old")
	release, err := LockService(l.home)
	require.NoError(t, err)
	defer release()
	assert.Equal(t, "x: *** bad", l.monitor.Look(t.Context()).Projects[0].Problem)
}

func TestLookKnowsEndedRunsWithoutAService(t *testing.T) {
	l := newLook(t)
	l.project("p", model.Report{Time: time.Now(), Active: []model.Run{{ID: "r1", ItemID: "a"}}})
	assert.True(t, l.monitor.Look(t.Context()).Projects[0].Ended["r1"])
}

func TestMonitorRunNow(t *testing.T) {
	l := newLook(t)
	app := l.project("p", model.Report{})
	require.NoError(t, l.monitor.RunNow(t.Context(), app.Dir(), "work"))
	got, err := app.state.TakeRequests(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Request{{Rule: "work"}}, got)
}
