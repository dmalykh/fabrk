package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

const rules = `
variable "token" {
  sensitive = true
  default   = "s3cret-value"
}
identity "me" {
  env = { TOKEN = var.token }
}
trigger "issues" {
  id       = item.id
  identity = identity.me
  every    = "5m"
  command  = "touch polled; cat items.json"
}
rule "implement" {
  trigger  = trigger.issues
  identity = identity.me
  workdir  = "."
  when     = contains(item.labels, "ready") && length(item.blocked_by) == 0
  key      = item.id
  run      = "echo done"
}
rule "close" {
  trigger    = trigger.issues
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
	t        *testing.T
	root     string
	home     string
	version  string
	releases mock.Releases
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
	program := &program{out: &out, errOut: &errOut, exe: os.Args[0], environ: []string{"PATH=/usr/bin:/bin", "HOME=" + c.home}, version: c.version, releases: &c.releases}
	code = program.run(ctx, args)
	return code, out.String(), errOut.String()
}

func TestValidateOK(t *testing.T) {
	c := newTerminal(t)
	code, out, _ := c.call("validate", c.project("one", rules))
	assert.Equal(t, 0, code)
	for _, want := range []string{"one: ok, 1 trigger, 2 rules", "issues", "every 5m", "implement", "as me", `when contains(item.labels, "ready") && length(item.blocked_by) == 0`, "always", "done when item.closed"} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "s3cret")
}

func TestValidatePrintsAllErrors(t *testing.T) {
	c := newTerminal(t)
	code, _, errOut := c.call("validate", c.project("one", strings.ReplaceAll(rules, "identity = identity.me\n  workdir", "identity = identity.you\n  workdir")+"wen = 1"), c.project("two", "x = 1"))
	assert.Equal(t, 1, code)
	for _, want := range []string{"one: ", "identity.you", "wen", "two: "} {
		assert.Contains(t, errOut, want)
	}
}

func TestPlanTable(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	code, out, _ := c.call("plan", dir)
	assert.Equal(t, 0, code)
	assert.Regexp(t, `implement +a#1 +a#1 +start`, out)
	assert.Regexp(t, `implement +a#2 .*waits: length\(item.blocked_by\) == 0   \[item.blocked_by = \["a#1"\]\]`, out)
	assert.NoDirExists(t, filepath.Join(dir, ".fabrk"))
}

func TestAddThenWorkFromElsewhere(t *testing.T) {
	c := newTerminal(t)
	one, two := c.project("one", rules), c.project("two", rules)
	code, out, errOut := c.call("add", "--dir", one, "--dir", two)
	assert.Equal(t, 0, code, errOut)
	assert.Contains(t, out, one)
	t.Chdir(t.TempDir())
	code, out, _ = c.call("validate")
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "one: ok")
	assert.Contains(t, out, "two: ok")

	_, out, _ = c.call("validate", one)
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
	for _, command := range []string{"validate", "plan"} {
		code, _, errOut := c.call(command)
		assert.Equal(t, 1, code, command)
		assert.Contains(t, errOut, "no directories added", command)
		assert.Contains(t, errOut, "fabrk add <dir>", command)
	}
	code, out, _ := c.call("validate", ".")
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
	_, out, _ := c.call("validate")
	assert.NotContains(t, out, "one: ok")
	assert.Contains(t, out, "two: ok")
	assert.FileExists(t, filepath.Join(one, "rules.hcl"))
}

func TestPlanNamesALimitOnce(t *testing.T) {
	assert.Equal(t, "limit: 3 in total", decision(model.Verdict{State: model.VerdictLimit, Why: "limit: 3 in total"}))
	assert.Equal(t, "stuck: failed", decision(model.Verdict{State: model.VerdictStuck, Why: "failed"}))
	assert.Equal(t, "start", decision(model.Verdict{State: model.VerdictStart}))
}

func TestForeground(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	c.call("add", dir)
	ctx, stop := context.WithCancel(t.Context())
	type result struct {
		code   int
		stdout string
	}
	ended := make(chan result, 1)
	go func() {
		code, out, _ := c.callFor(ctx, "start", "--foreground")
		ended <- result{code, out}
	}()
	require.Eventually(t, func() bool {
		text, _ := os.ReadFile(filepath.Join(dir, ".fabrk", "report.json"))
		return strings.Contains(string(text), "a#2")
	}, 10*time.Second, 10*time.Millisecond)

	code, _, errOut := c.call("start", "--foreground")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "already running")
	stop()
	first := <-ended
	assert.Equal(t, 0, first.code)
	assert.Contains(t, first.stdout, "2 items: 1 ")
	assert.NotContains(t, first.stdout, "item.blocked_by", "the log has no reasons")
}

func TestUsage(t *testing.T) {
	c := newTerminal(t)
	for _, args := range [][]string{{"nope"}, {"-"}, {"add"}, {"remove"}, {"add", "--nope", "dir"}, {"start", "--nope"}, {"start", "."}, {"stop", "now"}} {
		code, _, errOut := c.call(args...)
		assert.Equal(t, 2, code, args)
		assert.NotEmpty(t, errOut, args)
	}
	for _, args := range [][]string{{}, {"help"}, {"--help"}, {"-h"}, {"start", "--help"}} {
		code, out, _ := c.call(args...)
		assert.Equal(t, 0, code, args)
		assert.Contains(t, out, "fabrk start", args)
		assert.NotContains(t, out, "wrap", args)
	}
}

func TestOldCommands(t *testing.T) {
	c := newTerminal(t)
	for old, want := range map[string]string{"run": "fabrk start", "ps": "use: fabrk\n", "output": "open the item", "check": "fabrk validate", "dry": "fabrk plan"} {
		code, _, errOut := c.call(old, "x")
		assert.Equal(t, 2, code, old)
		assert.Contains(t, errOut, want, old)
	}
}

func TestInterval(t *testing.T) {
	for duration, want := range map[time.Duration]string{
		90 * time.Minute: "1h30m", time.Hour: "1h", 5 * time.Minute: "5m", 90 * time.Second: "1m30s", 10 * time.Second: "10s",
	} {
		assert.Equal(t, want, interval(duration))
	}
}
