package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fails runs a command that must end with exit code 1 and returns what it printed.
func (w *world) fails(args ...string) string {
	w.t.Helper()
	output, err := w.command(fabrk, args...).CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(w.t, err, &exit, string(output))
	assert.Equal(w.t, 1, exit.ExitCode(), string(output))
	return string(output)
}

// background starts the service and stops it at the end of the test.
func (w *world) background() {
	w.t.Helper()
	w.t.Cleanup(func() {
		_ = w.command(fabrk, "stop").Run()
		w.endRuns()
	})
	assert.Contains(w.t, w.fabrk("start"), "started")
}

func TestStartStop(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")), `[{"id":"a"}]`)
	w.fabrk("add", "p")
	w.hold()
	w.background()
	w.waitLog("start", 1)
	assert.Contains(t, w.fails("start"), "already running")

	log := filepath.Join(w.root, ".fabrk", "service.log")
	info, err := os.Stat(log)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	assert.Contains(t, w.fabrk("stop"), "stopped")
	assert.Contains(t, w.fails("stop"), "not running")
	assert.Empty(t, w.log("end"), "the running command goes on")
	w.letGo()
	w.waitLog("end", 1)
	text, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Contains(t, string(text), "▶ start")
	assert.NotContains(t, string(text), "w-token")
	w.background() // the lock is free
}

func TestStopWithoutService(t *testing.T) {
	w := newWorld(t)
	assert.Contains(t, w.fails("stop"), "not running")

	other := exec.Command("sleep", "60")
	require.NoError(t, other.Start())
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	w.write(".fabrk/service.lock", strconv.Itoa(other.Process.Pid)+"\n")
	assert.Contains(t, w.fails("stop"), "not running")

	// An older fabrk has the lock and wrote no pid; the one in the file is from before.
	lock, err := os.Open(filepath.Join(w.root, ".fabrk", "service.lock"))
	require.NoError(t, err)
	defer lock.Close()
	require.NoError(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))
	assert.Contains(t, w.fails("stop"), "Ctrl+C")
	assert.NoError(t, other.Process.Signal(syscall.Signal(0)), "another program is never stopped")
}

func TestStopForeground(t *testing.T) {
	w := newWorld(t)
	cmd := w.command(fabrk, "start", "--foreground")
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	w.eventually(func() bool {
		text, _ := os.ReadFile(filepath.Join(w.root, ".fabrk", "service.lock"))
		return strings.HasPrefix(string(text), fmt.Sprintf("%d\n", cmd.Process.Pid))
	})
	w.fabrk("stop")
	select {
	case err := <-ended:
		assert.NoError(t, err)
	case <-time.After(soon):
		t.Fatal("it goes on")
	}
}

func TestStartShowsWhyItFailed(t *testing.T) {
	w := newWorld(t)
	require.NoError(t, os.MkdirAll(filepath.Join(w.root, ".fabrk", "service.lock"), 0o700))
	w.write(".fabrk/service.log", "an old line\n")
	output := w.fails("start")
	assert.Contains(t, output, "is a directory")
	assert.NotContains(t, output, "an old line")
}

func TestStartWithoutPs(t *testing.T) {
	w := newWorld(t)
	tools := filepath.Join(w.root, "tools")
	require.NoError(t, os.Mkdir(tools, 0o700))
	require.NoError(t, os.Symlink("/bin/bash", filepath.Join(tools, "bash")))
	cmd := w.command(fabrk, "start")
	cmd.Env[0] = "PATH=" + tools
	output, err := cmd.CombinedOutput()
	text, _ := os.ReadFile(filepath.Join(w.root, ".fabrk", "service.lock"))
	first, _, _ := strings.Cut(string(text), "\n")
	pid, convertErr := strconv.Atoi(first)
	require.NoError(t, convertErr)
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		assert.Eventually(t, func() bool { return syscall.Kill(pid, 0) != nil }, 10*time.Second, 20*time.Millisecond, "it writes into the folder until it ends")
	})
	require.NoError(t, err, string(output))
}

func TestTwoStartsAtOnce(t *testing.T) {
	w := newWorld(t)
	t.Cleanup(func() { _ = w.command(fabrk, "stop").Run() })
	answers := make(chan string, 4)
	for range cap(answers) {
		go func() {
			output, _ := w.command(fabrk, "start").CombinedOutput()
			answers <- string(output)
		}()
	}
	started := 0
	for range cap(answers) {
		if answer := <-answers; strings.Contains(answer, "started") {
			started++
		} else {
			assert.Equal(t, "fabrk is already running here\n", answer)
		}
	}
	assert.Equal(t, 1, started)
}

func TestProblemOfAProjectIsSaved(t *testing.T) {
	w := newWorld(t)
	good := rule("work", "writer", claude("run"))
	w.project("p", good+"\nwen = 1", `[]`)
	w.fabrk("add", "p")
	w.background()
	problems := func() string {
		text, _ := os.ReadFile(filepath.Join(w.root, ".fabrk", "problems.json"))
		return string(text)
	}
	w.eventually(func() bool { return strings.Contains(problems(), "wen") })
	w.project("p", good, `[]`)
	w.eventually(func() bool { return !strings.Contains(problems(), "wen") })
}
