package process

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// TestMain lets the test binary be the fabrk binary for `wrap`, and a parent that gets killed.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "wrap" {
		os.Exit(Wrap(os.Args[2]))
	}
	if len(os.Args) == 4 && os.Args[1] == "start-and-hang" {
		runner := newRunner(os.Args[2])
		if err := runner.Start(context.Background(), newRun(os.Args[2], "item", os.Args[3]), model.Identity{}); err != nil {
			panic(err)
		}
		fmt.Println("started")
		time.Sleep(time.Minute)
	}
	os.Exit(m.Run())
}

// noRaceDelay: with -race every process waits a second at its end, and the wrapper would hold its lock that long.
const noRaceDelay = "GORACE=atexit_sleep_ms=0"

func newRunner(dir string) *Runner { return newRunnerIn(dir, "project") }

func newRunnerIn(dir, project string) *Runner {
	return New(slog.New(slog.DiscardHandler), Config{
		RunsDir:   filepath.Join(dir, project, ".fabrk", "runs"),
		LocksDir:  filepath.Join(dir, "locks"),
		Exe:       os.Args[0],
		Environ:   []string{"PATH=/usr/bin:/bin", "FABRK_VAR_x=hidden", noRaceDelay},
		StopGrace: 200 * time.Millisecond,
	})
}

func newRun(dir, itemID, command string) model.Run {
	return model.Run{
		ID: model.NewRunID(), Rule: "review", ItemID: itemID, Command: command, Workdir: dir,
		Started: time.Now(), Item: json.RawMessage(`{"title":"it's"}`),
	}
}

func start(t *testing.T, runner *Runner, run model.Run) {
	t.Helper()
	require.NoError(t, runner.Start(t.Context(), run, model.Identity{Env: map[string]string{"GH_TOKEN": "s3cret"}}))
	t.Cleanup(func() { _ = runner.Stop(context.Background(), run, model.Identity{}) })
}

func status(t *testing.T, runner *Runner, run model.Run) model.RunStatus {
	t.Helper()
	got, err := runner.Status(t.Context(), run)
	require.NoError(t, err)
	return got
}

func waitEnd(t *testing.T, runner *Runner, run model.Run) model.RunStatus {
	t.Helper()
	require.Eventually(t, func() bool { return status(t, runner, run).State != model.RunRunning }, 10*time.Second, 10*time.Millisecond)
	return status(t, runner, run)
}

func read(t *testing.T, runner *Runner, run model.Run, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(runner.cfg.RunsDir, run.ID, name))
	require.NoError(t, err)
	return string(text)
}

// pid waits for the process group of the command.
func pid(t *testing.T, runner *Runner, run model.Run) int {
	t.Helper()
	var number int
	require.Eventually(t, func() bool {
		text, err := os.ReadFile(filepath.Join(runner.cfg.RunsDir, run.ID, pidFile))
		if err != nil {
			return false
		}
		first, _, _ := strings.Cut(string(text), "\n")
		number, err = strconv.Atoi(first)
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)
	return number
}

// alive ignores processes that ended but that nobody waited for, as in a container without an init.
func alive(group int) bool {
	output, _ := exec.Command("ps", "-A", "-o", "pgid=,stat=").Output()
	for line := range strings.Lines(string(output)) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == strconv.Itoa(group) && !strings.HasPrefix(fields[1], "Z") {
			return true
		}
	}
	return false
}

func TestStartAndExit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "echo out; echo err >&2; exit 7")
	start(t, runner, run)

	got := waitEnd(t, runner, run)

	assert.Equal(t, model.RunExited, got.State)
	assert.Equal(t, 7, got.Code)
	assert.WithinDuration(t, time.Now(), got.Ended, 10*time.Second)
	assert.Equal(t, "out\n", read(t, runner, run, "stdout"))
	assert.Equal(t, "err\n", read(t, runner, run, "stderr"))
	runs, err := runner.List(t.Context())
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, run.ID, runs[0].ID)
	assert.JSONEq(t, string(run.Item), string(runs[0].Item))
}

func TestEnvironment(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	runner := newRunner(dir)
	run := newRun(dir, "a", `echo "$FABRK_ITEM|$FABRK_RUN_ID|$FABRK_RULE|$GH_TOKEN|$FABRK_VAR_x|$PWD"; echo result > "$FABRK_OUTPUT"`)
	start(t, runner, run)
	waitEnd(t, runner, run)
	assert.Equal(t, `{"title":"it's"}|`+run.ID+"|review|s3cret||"+dir+"\n", read(t, runner, run, "stdout"))
	assert.Equal(t, "result\n", read(t, runner, run, "output"))
}

func TestLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first, second := newRunnerIn(dir, "one"), newRunnerIn(dir, "two")
	run := newRun(dir, "a", "sleep 60")
	start(t, first, run)

	err := second.Start(t.Context(), newRun(dir, "a", "true"), model.Identity{})
	require.ErrorIs(t, err, core.ErrLocked)
	for _, want := range []string{filepath.Join(dir, "one"), "review", run.ID} {
		assert.ErrorContains(t, err, want)
	}
	runs, err := second.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, runs)

	start(t, second, newRun(dir, "b", "true"))

	require.NoError(t, first.Stop(t.Context(), run, model.Identity{}))
	again := newRun(dir, "a", "true")
	start(t, second, again)
	assert.NotEqual(t, model.RunRunning, status(t, first, run).State, "the lock belongs to another run now")
}

func TestSurvivesParent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	parent := exec.Command(os.Args[0], "start-and-hang", dir, "sleep 0.5; exit 4")
	stdout, err := parent.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, parent.Start())
	_, err = stdout.Read(make([]byte, 7))
	require.NoError(t, err)
	require.NoError(t, parent.Process.Kill())
	_ = parent.Wait()

	runner := newRunner(dir)
	runs, err := runner.List(t.Context())
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, model.RunRunning, status(t, runner, runs[0]).State)
	got := waitEnd(t, runner, runs[0])
	assert.Equal(t, model.RunExited, got.State)
	assert.Equal(t, 4, got.Code)
}

func TestWrapperKilled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "sleep 60")
	start(t, runner, run)
	group := pid(t, runner, run)
	wrapper, err := exec.Command("pgrep", "-f", "wrap .*"+run.ID).Output()
	require.NoError(t, err)
	number, err := strconv.Atoi(strings.TrimSpace(string(wrapper)))
	require.NoError(t, err)
	require.NoError(t, syscall.Kill(number, syscall.SIGKILL))

	assert.Equal(t, model.RunLost, waitEnd(t, runner, run).State)
	assert.Eventually(t, func() bool { return !alive(group) }, 5*time.Second, 10*time.Millisecond)
}

func TestNeverLostOnNormalEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	var group sync.WaitGroup
	for worker := range 5 {
		group.Go(func() {
			for range 20 {
				run := newRun(dir, strconv.Itoa(worker), "true")
				if !assert.NoError(t, runner.Start(t.Context(), run, model.Identity{})) {
					return
				}
				for {
					got, err := runner.Status(t.Context(), run)
					if !assert.NoError(t, err) || !assert.NotEqual(t, model.RunLost, got.State) {
						return
					}
					if got.State == model.RunExited {
						break
					}
				}
			}
		})
	}
	group.Wait()
}

func TestBackgroundChild(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "sleep 5 & exit 0")
	start(t, runner, run)
	assert.Equal(t, model.RunExited, waitEnd(t, runner, run).State)
	next := newRun(dir, "a", "true")
	start(t, runner, next)
	waitEnd(t, runner, next)
}

func TestStop(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "trap '' TERM; sleep 60; sleep 60")
	start(t, runner, run)
	group := pid(t, runner, run)
	require.NoError(t, runner.Stop(t.Context(), run, model.Identity{}))
	assert.False(t, alive(group))
	assert.Equal(t, model.RunExited, waitEnd(t, runner, run).State)
}

// The first process of the command ends at once, another one ignores the signal.
const stubborn = `(trap '' TERM; echo ready; while true; do sleep 0.05; done) | cat`

func TestStopEndsTheWholeCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", stubborn)
	start(t, runner, run)
	group := pid(t, runner, run)
	require.Eventually(t, func() bool { return read(t, runner, run, stdoutFile) != "" }, 10*time.Second, 10*time.Millisecond)

	stopped := make(chan error, 1)
	go func() { stopped <- runner.Stop(context.Background(), run, model.Identity{}) }()
	waitEnd(t, runner, run)
	assert.False(t, alive(group), "the lock is free only when nothing of the command is left")
	require.NoError(t, <-stopped)
}

func TestWrapperKilledEndsTheWholeCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", stubborn)
	start(t, runner, run)
	group := pid(t, runner, run)
	require.Eventually(t, func() bool { return read(t, runner, run, stdoutFile) != "" }, 10*time.Second, 10*time.Millisecond)
	wrapper, err := exec.Command("pgrep", "-f", "wrap .*"+run.ID).Output()
	require.NoError(t, err)
	number, err := strconv.Atoi(strings.TrimSpace(string(wrapper)))
	require.NoError(t, err)
	require.NoError(t, syscall.Kill(number, syscall.SIGKILL))

	assert.Equal(t, model.RunLost, waitEnd(t, runner, run).State)
	assert.Eventually(t, func() bool { return !alive(group) }, 5*time.Second, 10*time.Millisecond)
}

func TestStopRightAfterStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "sleep 60")
	start(t, runner, run)
	require.NoError(t, runner.Stop(t.Context(), run, model.Identity{}))
	assert.NotEqual(t, model.RunRunning, status(t, runner, run).State)
}

func TestStopCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "while ! test -e stopped; do sleep 0.05; done; exit 9")
	run.Stop = `echo "$GH_TOKEN $FABRK_RUN_ID" > stopped`
	start(t, runner, run)
	pid(t, runner, run)
	require.NoError(t, runner.Stop(t.Context(), run, model.Identity{Env: map[string]string{"GH_TOKEN": "w"}}))
	text, err := os.ReadFile(filepath.Join(dir, "stopped"))
	require.NoError(t, err)
	assert.Equal(t, "w "+run.ID+"\n", string(text))
}

func TestStopCommandFails(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "sleep 60")
	run.Stop = "echo broken >&2; exit 1"
	start(t, runner, run)
	assert.ErrorContains(t, runner.Stop(t.Context(), run, model.Identity{}), "broken")
	assert.NotEqual(t, model.RunRunning, status(t, runner, run).State, "the process is stopped anyway")
}

func TestItemTooLarge(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "true")
	run.Item = json.RawMessage(`{"body":"` + strings.Repeat("x", 200_000) + `"}`)
	require.ErrorIs(t, runner.Start(t.Context(), run, model.Identity{}), core.ErrItemTooLarge)
	runs, err := runner.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, runs)

	run.Item = json.RawMessage(`{"body":"` + strings.Repeat("x", 120_000) + `"}`)
	start(t, runner, run)
	assert.Equal(t, 0, waitEnd(t, runner, run).Code)
}

func TestMissingWorkdir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(filepath.Join(dir, "nope"), "a", "true")
	assert.ErrorContains(t, runner.Start(t.Context(), run, model.Identity{}), filepath.Join(dir, "nope"))
	run.Workdir = dir
	start(t, runner, run)
}

func TestOutput(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	written, printed := newRun(dir, "a", `echo log; echo result > "$FABRK_OUTPUT"`), newRun(dir, "b", "echo printed")
	for _, run := range []model.Run{written, printed} {
		start(t, runner, run)
		waitEnd(t, runner, run)
	}
	for id, want := range map[string]model.Output{
		written.ID: {Name: "output", Text: "result\n"}, printed.ID: {Name: "stdout", Text: "printed\n"},
	} {
		got, err := runner.Tail(t.Context(), id, 1000)
		require.NoError(t, err)
		assert.Equal(t, []model.Output{want}, got)
	}
}

func TestNoSecretsOnDisk(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "true")
	start(t, runner, run)
	waitEnd(t, runner, run)
	require.NoError(t, filepath.WalkDir(runner.cfg.RunsDir, func(path string, entry fs.DirEntry, err error) error {
		require.NoError(t, err)
		info, err := entry.Info()
		require.NoError(t, err)
		if entry.IsDir() {
			assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm(), path)
			return nil
		}
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), path)
		text, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.NotContains(t, string(text), "s3cret", path)
		return nil
	}))
}

func TestPrune(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	old, running := newRun(dir, "a", "true"), newRun(dir, "b", "sleep 60")
	start(t, runner, old)
	start(t, runner, running)
	waitEnd(t, runner, old)

	ids, err := runner.Prune(t.Context(), time.Now().Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, ids)
	ids, err = runner.Prune(t.Context(), time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []string{old.ID}, ids)
	runs, err := runner.List(t.Context())
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, running.ID, runs[0].ID)
}

func TestTail(t *testing.T) {
	dir := t.TempDir()
	runner := newRunner(dir)
	folder := func(files map[string]string) string {
		id := model.NewRunID()
		require.NoError(t, os.MkdirAll(runner.runDir(id), 0o700))
		files["run.json"] = "{}"
		for name, text := range files {
			require.NoError(t, os.WriteFile(filepath.Join(runner.runDir(id), name), []byte(text), 0o600))
		}
		return id
	}
	long := strings.Repeat("ö", 50_000) + "the end"
	for name, test := range map[string]struct {
		files map[string]string
		want  []model.Output
	}{
		"nothing yet":      {map[string]string{}, nil},
		"both":             {map[string]string{"stdout": "out", "stderr": "err"}, []model.Output{{Name: "stdout", Text: "out"}, {Name: "stderr", Text: "err"}}},
		"empty":            {map[string]string{"stdout": "", "stderr": "err"}, []model.Output{{Name: "stderr", Text: "err"}}},
		"still running":    {map[string]string{"stdout": "out", "output": "half"}, []model.Output{{Name: "stdout", Text: "out"}}},
		"ended, a result":  {map[string]string{"stdout": "out", "output": "result", "exit": "0"}, []model.Output{{Name: "output", Text: "result"}}},
		"ended, no result": {map[string]string{"stdout": "out", "exit": "0"}, []model.Output{{Name: "stdout", Text: "out"}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := runner.Tail(t.Context(), folder(test.files), 1000)
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}

	got, err := runner.Tail(t.Context(), folder(map[string]string{"stdout": long}), 1000)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, got[0].Cut)
	assert.True(t, utf8.ValidString(got[0].Text))
	assert.InDelta(t, 1000, len(got[0].Text), 1)
	assert.True(t, strings.HasSuffix(got[0].Text, "the end"))

	for _, id := range []string{"nope", "../runs", ""} {
		_, err = runner.Tail(t.Context(), id, 1000)
		assert.ErrorIs(t, err, core.ErrRunNotFound, id)
	}
}

func TestStopErrorHasNoCutWord(t *testing.T) {
	assert.Equal(t, "short text", lastWords("short text"))
	got := lastWords("start " + strings.Repeat("s3cret-", 100) + " the end")
	assert.Equal(t, "the end", got)
}

func TestAlive(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", "sleep 30")
	start(t, runner, run)
	alive, err := runner.Alive(t.Context(), run)
	require.NoError(t, err)
	assert.True(t, alive)
	require.NoError(t, runner.Stop(t.Context(), run, model.Identity{}))
	alive, err = runner.Alive(t.Context(), run)
	require.NoError(t, err)
	assert.False(t, alive)
}

func TestEntriesShareTheItem(t *testing.T) {
	dir := t.TempDir()
	runner, other := newRunner(dir), newRunnerIn(dir, "other")
	entry := func(rule string) model.Run {
		run := newRun(dir, "item", "sleep 30")
		run.Rule = rule
		return run
	}
	first, second := entry("ask[a]"), entry("ask[b]")
	start(t, runner, first)
	start(t, runner, second)
	ctx := t.Context()
	require.ErrorIs(t, runner.Start(ctx, entry("ask[a]"), model.Identity{}), core.ErrLocked, "each one only once")
	require.ErrorIs(t, runner.Start(ctx, entry("decide"), model.Identity{}), core.ErrLocked)
	require.ErrorIs(t, runner.Start(ctx, entry("tell[a]"), model.Identity{}), core.ErrLocked, "another for_each")
	require.ErrorIs(t, other.Start(ctx, entry("ask[c]"), model.Identity{}), core.ErrLocked, "the same name in another project")

	require.NoError(t, runner.Stop(ctx, first, model.Identity{}))
	assert.Equal(t, model.RunRunning, status(t, runner, second).State, "it does not notice")
	require.ErrorIs(t, runner.Start(ctx, entry("decide"), model.Identity{}), core.ErrLocked)
	require.NoError(t, runner.Stop(ctx, second, model.Identity{}))
	last := entry("decide")
	last.Command = "true"
	start(t, runner, last)
	waitEnd(t, runner, last)
}

func TestResult(t *testing.T) {
	dir := t.TempDir()
	runner := newRunner(dir)
	for command, want := range map[string]string{
		`echo '{"a": 1}'`:                        `{"a": 1}`,
		`echo 'it is "B"'`:                       `"it is \"B\""`,
		`echo log; echo '[2]' > "$FABRK_OUTPUT"`: `[2]`,
		`true`:                                   `""`,
	} {
		run := newRun(dir, "item", command)
		start(t, runner, run)
		waitEnd(t, runner, run)
		result, err := runner.Result(t.Context(), run.ID)
		require.NoError(t, err)
		assert.Equal(t, want, string(result), command)
	}
	run := newRun(dir, "item", "head -c 1100000 /dev/zero | tr '\\0' x")
	start(t, runner, run)
	waitEnd(t, runner, run)
	_, err := runner.Result(t.Context(), run.ID)
	require.ErrorContains(t, err, "larger than 1024 KB")
}

func TestCommandReadsOutcomes(t *testing.T) {
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "item", `cat "$FABRK_RUNS"`)
	run.Runs = model.Outcomes{
		"triage": {OK: true, Ended: true, Result: json.RawMessage(`{"q":"$(x)"}`)}, "ask[a]": {Ended: true}, "ask[b]": {},
	}
	start(t, runner, run)
	waitEnd(t, runner, run)
	assert.JSONEq(t, `{"triage":{"ok":true,"ended":true,"result":{"q":"$(x)"}},"ask":{"a":{"ok":false,"ended":true,"result":null},"b":{"ok":false,"ended":false,"result":null}}}`,
		read(t, runner, run, stdoutFile))
}

func TestQuestionAndAnswers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", `cp "$FABRK_ANSWERS" answers; printf ' A or B?\n ' > "$FABRK_QUESTION"`)
	start(t, runner, run)
	assert.Equal(t, "A or B?", waitEnd(t, runner, run).Question)
	assert.Equal(t, "[]\n", read(t, runner, run, answersFile))

	run = newRun(dir, "b", `jq -r '.[0].answer' "$FABRK_ANSWERS"; head -c 20000 /dev/zero | tr '\0' x > "$FABRK_QUESTION"`)
	run.Said = []model.Said{{Question: "A or B?", Answer: "it's B"}}
	start(t, runner, run)
	question := waitEnd(t, runner, run).Question
	assert.Len(t, question, maxQuestion+len(" …"))
	assert.Equal(t, "it's B\n", read(t, runner, run, stdoutFile))
}

func TestNoteAndSession(t *testing.T) {
	dir := t.TempDir()
	runner := newRunner(dir)
	run := newRun(dir, "a", `echo '{"progress": " step 2 ", "session": "s1", "other": 1}' > "$FABRK_STATUS"; until [ -e go ]; do sleep 0.02; done
		echo '{"not_ready": "no design"}' > "$FABRK_STATUS"; echo "[$FABRK_SESSION]"`)
	run.Session = "s0"
	start(t, runner, run)
	require.Eventually(t, func() bool { return status(t, runner, run).Note != nil }, 10*time.Second, 10*time.Millisecond)
	assert.Equal(t, model.Note{Progress: "step 2", Session: "s1"}, *status(t, runner, run).Note)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go"), nil, 0o600))
	assert.Equal(t, model.Note{NotReady: "no design"}, *waitEnd(t, runner, run).Note)
	assert.Equal(t, "[s0]\n", read(t, runner, run, stdoutFile))

	for text, problem := range map[string]string{
		"":                                       "",
		"null":                                   "",
		`{"progress": "a`:                        "unexpected end",
		`{"usage": -1}`:                          "usage is less than zero",
		`{"progress": 1}`:                        "cannot unmarshal",
		`{"session": "a\u0000"}`:                 "session has a character",
		`"` + strings.Repeat("x", maxNote) + `"`: "larger than 16 KB",
	} {
		run := newRun(dir, "b", `cat text > "$FABRK_STATUS"`)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "text"), []byte(text), 0o600))
		start(t, runner, run)
		got := waitEnd(t, runner, run)
		assert.Nil(t, got.Note, text)
		assert.Equal(t, 0, got.Code)
		if problem == "" {
			assert.Empty(t, got.NoteProblem)
		}
		assert.Contains(t, got.NoteProblem, problem)
	}
}

func TestDamagedExitFile(t *testing.T) {
	dir := t.TempDir()
	runner := newRunner(dir)
	first, second := newRun(dir, "a", "true"), newRun(dir, "b", "true")
	for _, run := range []model.Run{first, second} {
		start(t, runner, run)
		waitEnd(t, runner, run)
	}
	require.NoError(t, os.WriteFile(filepath.Join(runner.runDir(first.ID), exitFile), nil, 0o600))
	assert.Equal(t, model.RunLost, status(t, runner, first).State)

	require.NoError(t, os.Remove(filepath.Join(runner.runDir(first.ID), exitFile)))
	require.NoError(t, os.Mkdir(filepath.Join(runner.runDir(first.ID), exitFile), 0o700))
	removed, err := runner.Prune(t.Context(), time.Now().Add(time.Hour))
	require.Error(t, err)
	assert.Equal(t, []string{second.ID}, removed, "one bad folder does not keep the others")
}
