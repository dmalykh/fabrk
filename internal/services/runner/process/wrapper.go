package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/procs"
)

const (
	lockDescriptor   = 3 // the first of exec.Cmd.ExtraFiles
	entryDescriptor  = 4 // the second, only for an entry of a for_each
	codeNotStarted   = 127
	codeSignalOffset = 128
)

// Wrap is the body of the hidden command `fabrk wrap <run-dir>`. It runs the command of the run and writes its exit code.
// The lock is released when this process ends.
func Wrap(runDir string) int {
	syscall.CloseOnExec(lockDescriptor) // a background child of the command must not keep the lock
	syscall.CloseOnExec(entryDescriptor)
	if err := wrap(runDir); err != nil {
		fmt.Fprintln(os.Stderr, "fabrk wrap:", err)
		return 1
	}
	return 0
}

func wrap(runDir string) error {
	text, err := os.ReadFile(filepath.Join(runDir, runFile))
	if err != nil {
		return err
	}
	var run model.Run
	if err := json.Unmarshal(text, &run); err != nil {
		return err
	}
	stdout, err := create(runDir, stdoutFile)
	if err != nil {
		return err
	}
	defer stdout.Close()
	stderr, err := create(runDir, stderrFile)
	if err != nil {
		return err
	}
	defer stderr.Close()

	cmd := exec.Command("bash", "-c", run.Command)
	cmd.Dir = run.Workdir
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(stderr, "fabrk:", err)
		return writeFile(runDir, exitFile, fmt.Sprintln(codeNotStarted))
	}
	pidErr := writeFile(runDir, pidFile, procs.Describe(cmd.Process.Pid))
	code := exitCode(cmd.Wait())
	endGroup(runDir, cmd.Process.Pid)
	return errors.Join(pidErr, writeFile(runDir, exitFile, fmt.Sprintln(code)))
}

// endGroup waits for the rest of a command that is being stopped, and kills it when its time is over.
// A command that ended by itself may leave something in the background.
func endGroup(runDir string, group int) {
	text, err := os.ReadFile(filepath.Join(runDir, stopFile))
	if err != nil {
		return
	}
	until, err := time.Parse(time.RFC3339Nano, string(text))
	for err == nil && time.Now().Before(until) {
		if syscall.Kill(-group, 0) != nil {
			return
		}
		time.Sleep(pollPause)
	}
	_ = syscall.Kill(-group, syscall.SIGKILL)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return codeNotStarted
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return codeSignalOffset + int(status.Signal())
	}
	return exit.ExitCode()
}

func create(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
}

// writeFile replaces the file at once, so nobody reads a half written one. It is on the disk first, or a crash of the computer could leave an empty one.
func writeFile(dir, name, text string) error {
	temp := filepath.Join(dir, "."+name)
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(dir, name))
}
