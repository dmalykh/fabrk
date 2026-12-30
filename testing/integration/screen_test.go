package integration

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNoCommandWithoutTerminal(t *testing.T) {
	assert.Contains(t, newWorld(t).fabrk(), "fabrk add <dir>")
}

// tty is the built program in a pseudo-terminal.
type tty struct {
	*world
	keys  *os.File
	ended chan error
	stop  func(os.Signal) error

	mu   sync.Mutex
	text strings.Builder
}

func (w *world) openScreen() *tty {
	w.t.Helper()
	cmd := w.command(fabrk)
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 120})
	require.NoError(w.t, err)
	s := &tty{world: w, keys: file, ended: make(chan error, 1), stop: cmd.Process.Signal}
	read := make(chan struct{})
	go func() {
		defer close(read)
		buffer := make([]byte, 4096)
		for {
			count, err := file.Read(buffer)
			s.mu.Lock()
			s.text.Write(buffer[:count])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		<-read
		s.ended <- err
	}()
	w.t.Cleanup(func() { _ = cmd.Process.Kill(); _ = file.Close() })
	return s
}

func (s *tty) shown() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

func (s *tty) waitFor(text string) {
	s.t.Helper()
	s.eventually(func() bool { return strings.Contains(s.shown(), text) }, "%q on the screen", text)
}

func (s *tty) press(keys string) {
	s.t.Helper()
	_, err := s.keys.WriteString(keys)
	require.NoError(s.t, err)
}

func (s *tty) leavesTheTerminalClean() {
	s.t.Helper()
	require.NoError(s.t, <-s.ended)
	assert.Contains(s.t, s.shown(), "\x1b[?1049l", "the alternate screen is left")
	assert.Greater(s.t, strings.LastIndex(s.shown(), "\x1b[?25h"), strings.LastIndex(s.shown(), "\x1b[?25l"), "the cursor is back")
}

func TestScreenInTerminal(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", `run = "echo hello-from-$FABRK_RULE; claude work-${item.id}"`), `[{"id":"thing","title":"Fix the door"}]`)
	w.fabrk("add", "p")
	w.hold()
	s := w.openScreen()
	s.waitFor("not running")
	t.Cleanup(func() { _ = w.command(fabrk, "stop").Run(); w.endRuns() })
	s.press("s")
	w.waitLog("start", 1)
	s.waitFor("Fix the door")
	s.waitFor("as writer")
	s.press("\r")
	s.waitFor("RUNS")
	s.press("\r")
	s.waitFor("hello-from-work")
	s.press("q")
	s.waitFor("HISTORY")
	s.press(":q\r")
	s.leavesTheTerminalClean()

	assert.Empty(t, w.log("end"))
	held, err := os.ReadFile(filepath.Join(w.root, ".fabrk", "service.lock"))
	require.NoError(t, err)
	assert.NotEmpty(t, held)
	assert.True(t, w.worksOn("p"), "the service goes on without the screen")
	w.letGo()
	w.waitLog("end", 1)

	again := w.openScreen()
	again.waitFor("running since")
	require.NoError(t, again.stop(syscall.SIGTERM))
	again.leavesTheTerminalClean()
}

func TestRestartInTerminal(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")+"\nwhen = item.ready"), `[{"id":"thing","ready":false}]`)
	w.fabrk("add", "p")
	s := w.openScreen()
	t.Cleanup(func() { _ = w.command(fabrk, "stop").Run(); w.endRuns() })
	s.waitFor("not running")
	s.press("s")
	s.waitFor("1 waiting")
	s.press("w")
	s.waitFor("needs item.ready")
	s.press("r")
	s.waitFor("Start work for thing anyway? y/n")
	assert.Empty(t, w.log("start"))
	s.press("y")
	w.waitLog("end", 1)
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 1, "only once")
	s.press(":q\r")
	s.leavesTheTerminalClean()
}
