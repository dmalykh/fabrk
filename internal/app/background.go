package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/pkg/flock"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
	"github.com/dmalykh/fabrk/pkg/procs"
)

const (
	serviceLogFile = "service.log"
	maxServiceLog  = 10 << 20
	maxStartError  = 2000 // bytes of the log that explain a failed start
	startWait      = 10 * time.Second
	stopWait       = 15 * time.Second
	servicePause   = 50 * time.Millisecond
)

// ErrNotRunning is the answer to stopping a service that does not run.
var ErrNotRunning = errors.New("fabrk is not running")

// ServiceLog is the file with the log of a service in the background.
func ServiceLog(home string) string { return filepath.Join(home, dataDir, serviceLogFile) }

func serviceLock(home string) string { return filepath.Join(home, dataDir, serviceLockFile) }

// ServiceRunning says if a service works on the added directories.
func ServiceRunning(home string) (bool, error) { return flock.Held(serviceLock(home)) }

func problemsFile(home string) string { return filepath.Join(home, dataDir, "problems.json") }

// SaveProblems writes down why the service cannot work on some directories, for the screen.
func SaveProblems(home string, problems map[string]string) error {
	return jsonfile.Write(problemsFile(home), problems)
}

func loadProblems(home string) map[string]string {
	problems := map[string]string{}
	if text, err := os.ReadFile(problemsFile(home)); err == nil {
		_ = json.Unmarshal(text, &problems) // without it the screen still has everything else
	}
	return problems
}

// startedAs says if the service that has the lock is this process.
func startedAs(home string, pid int) bool {
	text, err := os.ReadFile(serviceLock(home))
	if first, _, complete := strings.Cut(string(text), "\n"); err != nil || !complete || first != strconv.Itoa(pid) {
		return false
	}
	running, err := ServiceRunning(home)
	return err == nil && running
}

// serviceProcess returns the process that has the lock. A service of an older version did not write it down.
func serviceProcess(home string) (pid int, known bool) {
	text, err := os.ReadFile(serviceLock(home))
	if err != nil {
		return 0, false
	}
	return procs.Parse(string(text))
}

// StartService starts the service in the background. It goes on when this process and its terminal end.
func StartService(ctx context.Context, exe, home string, environ []string) error {
	running, err := ServiceRunning(home)
	if err != nil {
		return err
	}
	if running {
		return core.ErrAlreadyRunning
	}
	log, err := openServiceLog(home)
	if err != nil {
		return fmt.Errorf("start the service: %w", err)
	}
	defer log.Close()
	before, err := log.Seek(0, io.SeekEnd)
	if err != nil {
		return fmt.Errorf("start the service: %w", err)
	}

	cmd := exec.Command(exe, "start", "--foreground")
	cmd.Dir, cmd.Env = home, environ
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the service: %w", err)
	}
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait() // leaves no zombie; why it ended is in the log
		close(ended)
	}()
	for deadline := time.Now().Add(startWait); time.Now().Before(deadline); {
		if startedAs(home, cmd.Process.Pid) {
			return nil
		}
		select {
		case <-ended:
			if running, err := ServiceRunning(home); err == nil && running {
				return core.ErrAlreadyRunning // somebody else was faster
			}
			return fmt.Errorf("the service did not start: %s", logAfter(log, before))
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(servicePause):
		}
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	return fmt.Errorf("the service did not start in %s, see %s", startWait, ServiceLog(home))
}

func openServiceLog(home string) (*os.File, error) {
	path := ServiceLog(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	how := os.O_CREATE | os.O_RDWR | os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() > maxServiceLog {
		how |= os.O_TRUNC
	}
	return os.OpenFile(path, how, 0o600)
}

func logAfter(log *os.File, offset int64) string {
	text, _ := io.ReadAll(io.NewSectionReader(log, offset, maxStartError))
	return strings.TrimSpace(string(text))
}

// StopService ends the service and waits for it. Running commands go on.
func StopService(ctx context.Context, home string) error {
	running, err := ServiceRunning(home)
	if err != nil {
		return err
	}
	if !running {
		return ErrNotRunning
	}
	pid, known := serviceProcess(home)
	if !known {
		return errors.New("fabrk is running, but its process cannot be identified (an older version?); stop it with Ctrl+C where it runs")
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("stop the service: %w", err)
	}
	for deadline := time.Now().Add(stopWait); time.Now().Before(deadline); {
		if running, err := ServiceRunning(home); err != nil || !running {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(servicePause):
		}
	}
	return fmt.Errorf("the service (process %d) did not stop in %s", pid, stopWait)
}
