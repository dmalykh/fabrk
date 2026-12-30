package app

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "wrap" {
		os.Exit(Wrap(os.Args[2]))
	}
	os.Exit(m.Run())
}

const rules = `
variable "token" {
  sensitive = true
}
identity "me" {
  env = { TOKEN = var.token }
}
trigger "items" {
  id       = item.id
  identity = identity.me
  every    = "1h"
  command  = "cat items.json"
}
rule "work" {
  trigger  = trigger.items
  identity = identity.me
  workdir  = "."
  when     = item.go
  run      = "echo done"
}
`

type buffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *buffer) Write(text []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(text)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
}

func newApp(t *testing.T) (*App, string, *buffer) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "rules.hcl", rules)
	write(t, dir, "secret.vars", `token = "s3cret"`)
	write(t, dir, "items.json", `[{"id":"a","go":false}]`)
	return openApp(t, dir)
}

func openApp(t *testing.T, dir string) (*App, string, *buffer) {
	t.Helper()
	home, out := t.TempDir(), &buffer{}
	app, err := New(Config{Dir: dir, Home: home, Exe: os.Args[0], Out: out, Environ: []string{"PATH=/usr/bin:/bin", "HOME=" + home, "GORACE=atexit_sleep_ms=0"}})
	require.NoError(t, err)
	return app, dir, out
}

func TestCheck(t *testing.T) {
	app, dir, _ := newApp(t)
	require.NoError(t, app.Load(t.Context()))
	assert.Empty(t, app.Warnings(t.Context()))
	assert.Len(t, app.Project().Rules, 1)

	write(t, dir, "rules.hcl", strings.Replace(rules, `"."`, `"/nope"`, 1))
	require.NoError(t, app.Load(t.Context()))
	warnings := app.Warnings(t.Context())
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "/nope")

	write(t, dir, "rules.hcl", strings.Replace(rules, `"."`, `"/nope/${item.id}"`, 1))
	require.NoError(t, app.Load(t.Context()))
	assert.Empty(t, app.Warnings(t.Context()), "depends on the item")
}

func TestCheckWarnsNotIgnored(t *testing.T) {
	app, dir, _ := newApp(t)
	require.NoError(t, exec.Command("git", "init", "-q", dir).Run())
	require.NoError(t, app.Load(t.Context()))
	warnings := strings.Join(app.Warnings(t.Context()), "\n")
	assert.Contains(t, warnings, "secret.vars")
	assert.Contains(t, warnings, ".fabrk/")
	write(t, dir, ".gitignore", "secret.vars\n.fabrk/\n")
	assert.Empty(t, app.Warnings(t.Context()))
}

func TestReloadIsConnected(t *testing.T) {
	app, dir, out := newApp(t)
	require.NoError(t, app.Load(t.Context()))
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- app.Run(ctx) }()

	reaches := func(condition func(status Status) bool) {
		t.Helper()
		require.Eventually(t, func() bool {
			status, err := app.Status(t.Context())
			return err == nil && condition(status)
		}, 10*time.Second, 20*time.Millisecond)
	}
	reaches(func(status Status) bool { return len(status.Report.Verdicts) == 1 })

	write(t, dir, "rules.hcl", rules+"\nwen = 1")
	reaches(func(status Status) bool { return strings.Contains(status.Report.ConfigError, "wen") })

	write(t, dir, "secret.vars", `token = "n3wsecret"`)
	write(t, dir, "rules.hcl", strings.Replace(rules, "item.go", "!item.go", 1))
	reaches(func(status Status) bool {
		return status.Report.ConfigError == "" && len(status.Report.Verdicts) == 1 && status.Report.Verdicts[0].Why == "already done"
	})
	_, err := app.out.Write([]byte("n3wsecret s3cret"))
	require.NoError(t, err)
	stop()
	require.NoError(t, <-ended)
	assert.NotContains(t, out.String(), "s3cret")
	assert.NotContains(t, out.String(), "n3w")
	assert.Contains(t, out.String(), "reload")
}

func TestLock(t *testing.T) {
	first, dir, _ := newApp(t)
	second, _, _ := openApp(t, dir)
	status, err := first.Status(t.Context())
	require.NoError(t, err)
	assert.False(t, status.Running)

	release, err := first.Lock()
	require.NoError(t, err)
	_, err = second.Lock()
	require.ErrorIs(t, err, core.ErrAlreadyRunning)
	status, err = second.Status(t.Context())
	require.NoError(t, err)
	assert.True(t, status.Running)

	release()
	release, err = second.Lock()
	require.NoError(t, err)
	release()
}
