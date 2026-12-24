package main

import (
	"bytes"
	"context"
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

const rules = `
variable "token" {
  sensitive = true
  default   = "s3cret-value"
}
identity "me" {
  env = { TOKEN = var.token }
}
source "issues" {
  id       = item.id
  identity = identity.me
  every    = "5m"
  command  = "touch polled; cat items.json"
}
rule "implement" {
  source   = source.issues
  identity = identity.me
  workdir  = "."
  when     = contains(item.labels, "ready") && length(item.blocked_by) == 0
  key      = item.id
  run      = "echo done"
}
rule "close" {
  source    = source.issues
  identity  = identity.me
  workdir   = "."
  done_when = item.closed
  run       = "echo close"
}
`

const items = `[
  {"id":"a#1","labels":["ready"],"blocked_by":[],"closed":true},
  {"id":"a#2","labels":["ready"],"blocked_by":["a#1"],"closed":true}
]`

type terminal struct {
	t    *testing.T
	root string
	home string
}

func newTerminal(t *testing.T) *terminal {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return &terminal{t: t, root: root, home: filepath.Join(root, "home")}
}

func (c *terminal) project(name, text string) string {
	c.t.Helper()
	dir := filepath.Join(c.root, name)
	require.NoError(c.t, os.MkdirAll(dir, 0o700))
	require.NoError(c.t, os.WriteFile(filepath.Join(dir, "rules.hcl"), []byte(text), 0o600))
	require.NoError(c.t, os.WriteFile(filepath.Join(dir, "items.json"), []byte(items), 0o600))
	return dir
}

// call runs a command as if it was typed.
func (c *terminal) call(args ...string) (code int, stdout, stderr string) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(c.t.Context(), 10*time.Second)
	defer cancel()
	return c.callFor(ctx, args...)
}

func (c *terminal) callFor(ctx context.Context, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	program := &program{out: &out, errOut: &errOut, exe: os.Args[0], environ: []string{"PATH=/usr/bin:/bin", "HOME=" + c.home}}
	code = program.run(ctx, args)
	return code, out.String(), errOut.String()
}

func TestCheckOK(t *testing.T) {
	c := newTerminal(t)
	code, out, _ := c.call("check", c.project("one", rules))
	assert.Equal(t, 0, code)
	for _, want := range []string{"one: ok, 1 source, 2 rules", "issues", "every 5m", "implement", "as me", `when contains(item.labels, "ready") && length(item.blocked_by) == 0`, "always", "done when item.closed"} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "s3cret")
}

func TestCheckPrintsAllErrors(t *testing.T) {
	c := newTerminal(t)
	code, _, errOut := c.call("check", c.project("one", strings.ReplaceAll(rules, "identity = identity.me\n  workdir", "identity = identity.you\n  workdir")+"wen = 1"), c.project("two", "x = 1"))
	assert.Equal(t, 1, code)
	for _, want := range []string{"one: ", "identity.you", "wen", "two: "} {
		assert.Contains(t, errOut, want)
	}
}

func TestRunRefusesBrokenConfig(t *testing.T) {
	c := newTerminal(t)
	good := c.project("good", rules)
	code, _, errOut := c.call("run", good, c.project("bad", "x = 1"))
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "bad: ")
	assert.NoFileExists(t, filepath.Join(good, "polled"))
}

func TestRunTwiceSameDir(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	require.NoError(t, os.Symlink(dir, filepath.Join(c.root, "link")))
	ctx, stop := context.WithCancel(t.Context())
	type result struct {
		code   int
		stdout string
	}
	ended := make(chan result, 1)
	go func() {
		code, out, _ := c.callFor(ctx, "run", dir, filepath.Join(c.root, "link"))
		ended <- result{code, out}
	}()
	require.Eventually(t, func() bool { _, err := os.Stat(filepath.Join(dir, "polled")); return err == nil }, 10*time.Second, 10*time.Millisecond)

	code, _, errOut := c.call("run", dir)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, dir+": fabrk is already running here")

	require.Eventually(t, func() bool {
		_, out, _ := c.call("ps", dir)
		return strings.Contains(out, "a#2")
	}, 10*time.Second, 50*time.Millisecond)
	_, out, _ := c.call("ps", dir)
	assert.Contains(t, out, "running since")
	assert.Regexp(t, `source issues   2 items   polled \d+s ago   next in 4m`, out)
	stop()
	first := <-ended
	assert.Equal(t, 0, first.code, "the link is the same directory")
	assert.Contains(t, first.stdout, "2 items: 1 ")
	assert.NotContains(t, first.stdout, "item.blocked_by", "reasons are in ps")
}

func TestDryTable(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	code, out, _ := c.call("dry", dir)
	assert.Equal(t, 0, code)
	assert.Regexp(t, `implement +a#1 +a#1 +start`, out)
	assert.Regexp(t, `implement +a#2 .*waits: length\(item.blocked_by\) == 0   \[item.blocked_by = \["a#1"\]\]`, out)
	assert.NoDirExists(t, filepath.Join(dir, ".fabrk"))
}

func saveReport(t *testing.T, dir string, report model.Report) {
	t.Helper()
	text, err := json.Marshal(report)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".fabrk"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".fabrk", "report.json"), text, 0o600))
}

func sampleReport() model.Report {
	now := time.Now()
	verdict := func(rule, item string, state model.VerdictState, why string) model.Verdict {
		return model.Verdict{Rule: rule, ItemID: item, State: state, Why: why}
	}
	return model.Report{
		Time: now, Started: now.Add(-time.Hour), ConfigLoaded: now.Add(-time.Minute), MaxParallel: 3,
		Sources: []model.SourceReport{
			{Name: "issues", Polled: now.Add(-time.Minute), Next: now.Add(4 * time.Minute), ItemIDs: []string{"p#1", "p#2", "p#3", "p#4\x1b[2J"}, Rules: []string{"implement", "close"}},
			{Name: "prs", Error: "no network\x1b[2J"},
		},
		Verdicts: []model.Verdict{
			verdict("implement", "p#1", model.VerdictRunning, "run k3m9x2p7q4ab, done when: item.pr"),
			verdict("implement", "p#2", model.VerdictWaits, `length(item.blocked_by) == 0   [item.blocked_by = ["p#1"]]`),
			{Rule: "implement", ItemID: "p#3", Name: "third", State: model.VerdictNoMatch, Why: "labels"},
			verdict("implement", "p#4\x1b[2J", model.VerdictStuck, "failed 4 times"),
			verdict("close", "p#1", model.VerdictRunning, "implement is running"),
			verdict("close", "p#2", model.VerdictNoMatch, "merged"),
			verdict("close", "p#3", model.VerdictNoMatch, "merged"),
			verdict("close", "p#4\x1b[2J", model.VerdictDone, "already done"),
		},
		Active: []model.Run{
			{ID: "k3m9x2p7q4ab", Rule: "implement", Identity: "writer", ItemID: "p#1", Started: now.Add(-12 * time.Minute)},
			{ID: "goneitemrun1", Rule: "implement", Identity: "writer", ItemID: "p#9", ItemName: "ninth", Started: now.Add(-3 * time.Hour), Interactive: true},
		},
	}
}

func TestPs(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	saveReport(t, dir, sampleReport())
	code, out, errOut := c.call("ps", dir)
	assert.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "one   not running")
	assert.Contains(t, out, "1 of 3 runs, 1 interactive")
	assert.Regexp(t, `source issues   4 items   polled 1m ago\n`, out, "without the next poll, because fabrk is not running")
	assert.Regexp(t, `p#1 +implement +running 12m +run k3m9x2p7q4ab as writer, done when: item.pr`, out)
	assert.Regexp(t, `p#2 +implement +waits +length\(item.blocked_by\) == 0`, out)
	assert.Regexp(t, `third +- +no rule +implement: labels; close: merged`, out)
	assert.Regexp(t, `p#4.* +implement +stuck +failed 4 times`, out)
	assert.Regexp(t, `ninth +implement +running 3h +run goneitemrun1 as writer`, out)
	assert.Contains(t, out, "last poll failed: no network")
	assert.NotContains(t, out, "\x1b")
}

func TestPsNeverRan(t *testing.T) {
	c := newTerminal(t)
	code, out, _ := c.call("ps", c.project("one", rules))
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "one   has not run yet")
}

func TestPsWithBrokenConfig(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", "x = 1")
	report := sampleReport()
	report.ConfigError = "rules.hcl:1: x"
	saveReport(t, dir, report)
	code, out, _ := c.call("ps", dir)
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "p#1")
	assert.Contains(t, out, "configuration error: rules.hcl:1: x")
}

func TestAddThenRunFromElsewhere(t *testing.T) {
	c := newTerminal(t)
	one, two := c.project("one", rules), c.project("two", rules)
	code, out, errOut := c.call("add", "--dir", one, "--dir", two)
	assert.Equal(t, 0, code, errOut)
	assert.Contains(t, out, one)
	t.Chdir(t.TempDir())
	code, out, _ = c.call("check")
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "one: ok")
	assert.Contains(t, out, "two: ok")

	_, out, _ = c.call("check", one)
	assert.NotContains(t, out, "two: ok")
}

func TestAddTakesPaths(t *testing.T) {
	for name, args := range map[string][]string{
		"path":                {"add", ".", "../two"},
		"command with dashes": {"--add", ".", "../two"},
		"flag":                {"add", "--dir", ".", "--dir=../two"},
		"path before flag":    {"add", ".", "--dir", "../two"},
		"flag before path":    {"add", "--dir", ".", "../two"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTerminal(t)
			one, two := c.project(".fabrk", rules), c.project("two", rules)
			t.Chdir(one)
			code, out, errOut := c.call(args...)
			assert.Equal(t, 0, code, errOut)
			assert.Contains(t, out, "2 directories added:\n  "+one+"\n  "+two+"\n")
			code, out, errOut = c.call("remove", ".")
			assert.Equal(t, 0, code, errOut)
			assert.Contains(t, out, "1 directory added:\n  "+two+"\n")
		})
	}
}

func TestAddErrors(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	empty := filepath.Join(c.root, "empty")
	require.NoError(t, os.Mkdir(empty, 0o700))
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"no directory": {[]string{"add"}, "fabrk: add needs a directory, for example: fabrk add .\n"},
		"remove":       {[]string{"remove"}, "fabrk: remove needs a directory, for example: fabrk remove .\n"},
		"missing":      {[]string{"add", dir + "/gone"}, dir + "/gone: no such directory\n"},
		"file":         {[]string{"add", dir + "/rules.hcl"}, dir + "/rules.hcl: this is a file, not a directory\n"},
		"no hcl files": {[]string{"add", empty}, empty + ": no .hcl files in the directory\n"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, errOut := c.call(test.args...)
			assert.Equal(t, test.want, errOut)
		})
	}
}

func TestNothingAdded(t *testing.T) {
	c := newTerminal(t)
	t.Chdir(c.project("one", rules))
	for _, command := range []string{"check", "dry", "ps"} {
		code, _, errOut := c.call(command)
		assert.Equal(t, 1, code, command)
		assert.Contains(t, errOut, "no directories added", command)
		assert.Contains(t, errOut, "fabrk add <dir>", command)
	}
	code, out, _ := c.call("check", ".")
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "one: ok")
}

func TestAddRefuses(t *testing.T) {
	c := newTerminal(t)
	empty := filepath.Join(c.root, "empty")
	require.NoError(t, os.Mkdir(empty, 0o700))
	code, _, errOut := c.call("add", "--dir", c.project("one", rules), "--dir", empty)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, empty)
	assert.NoFileExists(t, filepath.Join(c.home, ".fabrk", "dirs.json"))
}

func TestRemove(t *testing.T) {
	c := newTerminal(t)
	one, two := c.project("one", rules), c.project("two", rules)
	c.call("add", "--dir", one, "--dir", two)
	code, _, _ := c.call("remove", "--dir", one)
	assert.Equal(t, 0, code)
	_, out, _ := c.call("check")
	assert.NotContains(t, out, "one: ok")
	assert.Contains(t, out, "two: ok")
	assert.FileExists(t, filepath.Join(one, "rules.hcl"))
}

func TestOutputCommand(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	run := filepath.Join(dir, ".fabrk", "runs", "k3m9x2p7q4ab")
	require.NoError(t, os.MkdirAll(run, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(run, "run.json"), []byte("{}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(run, "stdout"), []byte("hello s3cret-value\n"), 0o600))
	c.call("add", "--dir", dir)
	code, out, _ := c.call("output", "k3m9x2p7q4ab")
	assert.Equal(t, 0, code)
	assert.Equal(t, "hello ***\n", out)
	code, _, errOut := c.call("output", "nope")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "nope")
}

func TestUsage(t *testing.T) {
	c := newTerminal(t)
	for _, args := range [][]string{{"nope"}, {"add"}, {"remove"}, {"add", "--nope", "dir"}, {"output"}, {"run", "--nope"}} {
		code, _, errOut := c.call(args...)
		assert.Equal(t, 2, code, args)
		assert.NotEmpty(t, errOut, args)
	}
	for _, args := range [][]string{{}, {"help"}, {"--help"}, {"run", "--help"}} {
		code, out, _ := c.call(args...)
		assert.Equal(t, 0, code, args)
		assert.Contains(t, out, "fabrk run", args)
		assert.NotContains(t, out, "wrap", args)
	}
}

func TestInterval(t *testing.T) {
	for duration, want := range map[time.Duration]string{
		90 * time.Minute: "1h30m", time.Hour: "1h", 5 * time.Minute: "5m", 90 * time.Second: "1m30s", 10 * time.Second: "10s",
	} {
		assert.Equal(t, want, interval(duration))
	}
}
