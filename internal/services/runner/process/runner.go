// Package process runs commands in processes that go on when fabrk ends.
//
// Every command has a wrapper process, `fabrk wrap <run-dir>`. The wrapper holds the lock of the item
// and writes the exit code. When the wrapper dies, the operating system releases the lock.
package process

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/flock"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
	"github.com/dmalykh/fabrk/pkg/procs"
)

const (
	runFile    = "run.json"
	pidFile    = "pid"
	exitFile   = "exit"
	stdoutFile = "stdout"
	stderrFile = "stderr"
	outputFile = "output"

	itemVariable       = "FABRK_ITEM"
	maxVariable        = 128 * 1024 // Linux: name, value and the final zero byte
	defaultStopGrace   = 10 * time.Second
	stopCommandTimeout = time.Minute
	pidDelay           = 2 * time.Second // the wrapper writes the pid file right after its start
	pollPause          = 20 * time.Millisecond
	maxErrorOutput     = 500
)

var (
	_ core.Runner = (*Runner)(nil)

	runIDPattern = regexp.MustCompile(`^[a-z0-9]+$`)
)

// Config has the settings of the Runner.
type Config struct {
	RunsDir   string // <project>/.fabrk/runs
	LocksDir  string // ~/.fabrk/locks
	Exe       string // the fabrk binary, for `wrap`
	Environ   []string
	StopGrace time.Duration // between SIGTERM and SIGKILL, default 10s
}

// Runner starts one wrapper process per run.
type Runner struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Runner {
	if cfg.StopGrace == 0 {
		cfg.StopGrace = defaultStopGrace
	}
	return &Runner{logger: logger.With("service", "runner"), cfg: cfg}
}

func (r *Runner) Start(ctx context.Context, run model.Run, identity model.Identity) error {
	if len(itemVariable)+len("=")+len(run.Item)+1 > maxVariable {
		return fmt.Errorf("%w: it has %d bytes, the source should print fewer fields", core.ErrItemTooLarge, len(run.Item))
	}
	if info, err := os.Stat(run.Workdir); err != nil || !info.IsDir() {
		return fmt.Errorf("the workdir %s does not exist", run.Workdir)
	}
	for _, dir := range []string{r.cfg.LocksDir, r.cfg.RunsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("start a run: %w", err)
		}
	}

	lock, ok, err := flock.Try(r.lockPath(run.ItemID))
	if err != nil {
		return fmt.Errorf("start a run: %w", err)
	}
	if !ok {
		return fmt.Errorf("%w: %s", core.ErrLocked, r.holder(run.ItemID))
	}
	if err := errors.Join(r.startWrapper(run, identity, lock), lock.Close()); err != nil {
		return fmt.Errorf("start a run: %w", errors.Join(err, os.RemoveAll(r.runDir(run.ID))))
	}
	r.logger.DebugContext(ctx, "run started", "run", run.ID, "rule", run.Rule, "item", run.ItemID)
	return nil
}

// startWrapper hands the lock over to a new wrapper process.
func (r *Runner) startWrapper(run model.Run, identity model.Identity, lock *os.File) error {
	project := filepath.Dir(filepath.Dir(r.cfg.RunsDir))
	if err := lock.Truncate(0); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(lock, "%s\n%s\n%s\n", run.ID, run.Rule, project); err != nil {
		return err
	}
	if err := os.Mkdir(r.runDir(run.ID), 0o700); err != nil {
		return err
	}
	if err := jsonfile.Write(filepath.Join(r.runDir(run.ID), runFile), run); err != nil {
		return err
	}
	wrapper := exec.Command(r.cfg.Exe, "wrap", r.runDir(run.ID))
	wrapper.Env = r.environ(run, identity)
	wrapper.ExtraFiles = []*os.File{lock}
	wrapper.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := wrapper.Start(); err != nil {
		return err
	}
	go func() { _ = wrapper.Wait() }() // leaves no zombie; the result is in the run folder
	return nil
}

func (r *Runner) environ(run model.Run, identity model.Identity) []string {
	return append(identity.Environ(r.cfg.Environ),
		itemVariable+"="+string(run.Item),
		"FABRK_RUN_ID="+run.ID,
		"FABRK_RULE="+run.Rule,
		"FABRK_OUTPUT="+filepath.Join(r.runDir(run.ID), outputFile),
	)
}

// Status looks at the lock first and then at the exit code. The other order would report a run that ends in between as lost.
func (r *Runner) Status(ctx context.Context, run model.Run) (model.RunStatus, error) {
	running, err := r.holdsLock(run)
	if err != nil {
		return model.RunStatus{}, err
	}
	if running {
		return model.RunStatus{State: model.RunRunning}, nil
	}
	code, ended, err := r.exitCode(run.ID)
	if errors.Is(err, fs.ErrNotExist) {
		r.stopLeftover(ctx, run)
		return model.RunStatus{State: model.RunLost}, nil
	}
	if err != nil {
		return model.RunStatus{}, fmt.Errorf("status of run %s: %w", run.ID, err)
	}
	return model.RunStatus{State: model.RunExited, Code: code, Ended: ended}, nil
}

func (r *Runner) exitCode(runID string) (int, time.Time, error) {
	path := filepath.Join(r.runDir(runID), exitFile)
	text, err := os.ReadFile(path)
	if err != nil {
		return 0, time.Time{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, time.Time{}, err
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(text)))
	return code, info.ModTime(), err
}

// stopLeftover stops a command whose wrapper was killed.
func (r *Runner) stopLeftover(ctx context.Context, run model.Run) {
	group, ok := r.processGroup(run.ID)
	if !ok {
		return
	}
	r.logger.WarnContext(ctx, "the wrapper of a run was killed, stopping its command", "run", run.ID)
	_ = syscall.Kill(-group, syscall.SIGTERM)
	time.AfterFunc(r.cfg.StopGrace, func() {
		if _, ok := r.processGroup(run.ID); ok {
			_ = syscall.Kill(-group, syscall.SIGKILL)
		}
	})
}

// Stop runs the stop command of the run, and then stops the process if it is still there.
func (r *Runner) Stop(ctx context.Context, run model.Run, identity model.Identity) error {
	stopErr := r.runStopCommand(ctx, run, identity)

	var group int
	found := false
	for deadline := time.Now().Add(pidDelay); !found && time.Now().Before(deadline); time.Sleep(pollPause) {
		if running, err := r.holdsLock(run); err != nil || !running {
			return errors.Join(stopErr, err)
		}
		group, found = r.processGroup(run.ID)
	}
	if !found {
		return errors.Join(stopErr, fmt.Errorf("stop run %s: its process was not found", run.ID))
	}
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		_ = syscall.Kill(-group, signal)
		if ended, err := r.waitEnd(ctx, run); ended || err != nil {
			return errors.Join(stopErr, err)
		}
	}
	return errors.Join(stopErr, fmt.Errorf("stop run %s: it is still running", run.ID))
}

func (r *Runner) runStopCommand(ctx context.Context, run model.Run, identity model.Identity) error {
	if run.Stop == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, stopCommandTimeout)
	defer cancel()
	var output bytes.Buffer
	cmd := exec.CommandContext(ctx, "bash", "-c", run.Stop)
	cmd.Dir = run.Workdir
	cmd.Env = r.environ(run, identity)
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(output.String())
		return fmt.Errorf("stop command of run %s: %w: %s", run.ID, err, text[max(0, len(text)-maxErrorOutput):])
	}
	return nil
}

func (r *Runner) waitEnd(ctx context.Context, run model.Run) (bool, error) {
	for deadline := time.Now().Add(r.cfg.StopGrace); time.Now().Before(deadline); {
		running, err := r.holdsLock(run)
		if err != nil || !running {
			return !running, err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(pollPause):
		}
	}
	return false, nil
}

// List returns all runs of the project, the oldest first.
func (r *Runner) List(ctx context.Context) ([]model.Run, error) {
	entries, err := os.ReadDir(r.cfg.RunsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the runs: %w", err)
	}
	var runs []model.Run
	for _, entry := range entries {
		var run model.Run
		text, err := os.ReadFile(filepath.Join(r.runDir(entry.Name()), runFile))
		if err == nil {
			err = json.Unmarshal(text, &run)
		}
		if err != nil {
			r.logger.DebugContext(ctx, "not a run folder", "name", entry.Name(), "error", err)
			continue
		}
		runs = append(runs, run)
	}
	slices.SortStableFunc(runs, func(a, b model.Run) int { return a.Started.Compare(b.Started) })
	return runs, nil
}

// Output returns what the command wrote to FABRK_OUTPUT, or else its stdout.
func (r *Runner) Output(_ context.Context, runID string) ([]byte, error) {
	if !runIDPattern.MatchString(runID) {
		return nil, core.ErrRunNotFound
	}
	if _, err := os.Stat(filepath.Join(r.runDir(runID), runFile)); err != nil {
		return nil, core.ErrRunNotFound
	}
	for _, name := range []string{outputFile, stdoutFile} {
		text, err := os.ReadFile(filepath.Join(r.runDir(runID), name))
		if err == nil {
			return text, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("output of run %s: %w", runID, err)
		}
	}
	return nil, nil
}

func (r *Runner) Tail(_ context.Context, runID string, limit int64) ([]model.Output, error) {
	if !runIDPattern.MatchString(runID) {
		return nil, core.ErrRunNotFound
	}
	if _, err := os.Stat(filepath.Join(r.runDir(runID), runFile)); err != nil {
		return nil, core.ErrRunNotFound
	}
	if _, err := os.Stat(filepath.Join(r.runDir(runID), exitFile)); err == nil {
		if result, err := r.tail(runID, outputFile, limit); err != nil || len(result) > 0 {
			return result, err
		}
	}
	stdout, err := r.tail(runID, stdoutFile, limit)
	if err != nil {
		return nil, err
	}
	stderr, err := r.tail(runID, stderrFile, limit)
	return append(stdout, stderr...), err
}

// tail returns nothing for a file that is missing or empty.
func (r *Runner) tail(runID, name string, limit int64) ([]model.Output, error) {
	file, err := os.Open(filepath.Join(r.runDir(runID), name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("output of run %s: %w", runID, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("output of run %s: %w", runID, err)
	}
	start := max(0, info.Size()-limit)
	text, err := io.ReadAll(io.NewSectionReader(file, start, limit))
	if err != nil {
		return nil, fmt.Errorf("output of run %s: %w", runID, err)
	}
	if len(text) == 0 {
		return nil, nil
	}
	return []model.Output{{Name: name, Text: strings.ToValidUTF8(string(text), ""), Cut: start > 0}}, nil
}

func (r *Runner) Prune(ctx context.Context, before time.Time) ([]string, error) {
	runs, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, run := range runs {
		status, err := r.Status(ctx, run)
		if err != nil {
			return removed, err
		}
		ended := status.Ended
		if status.State == model.RunLost {
			ended = run.Started
		}
		if status.State == model.RunRunning || !ended.Before(before) {
			continue
		}
		if err := os.RemoveAll(r.runDir(run.ID)); err != nil {
			return removed, fmt.Errorf("remove run %s: %w", run.ID, err)
		}
		removed = append(removed, run.ID)
	}
	return removed, nil
}

func (r *Runner) runDir(runID string) string { return filepath.Join(r.cfg.RunsDir, runID) }

func (r *Runner) lockPath(itemID string) string {
	sum := sha256.Sum256([]byte(itemID))
	return filepath.Join(r.cfg.LocksDir, hex.EncodeToString(sum[:]))
}

// holdsLock: the lock file names the run that has the lock.
func (r *Runner) holdsLock(run model.Run) (bool, error) {
	held, err := flock.Held(r.lockPath(run.ItemID))
	if err != nil || !held {
		return false, err
	}
	text, err := os.ReadFile(r.lockPath(run.ItemID))
	if err != nil {
		return false, fmt.Errorf("read the lock: %w", err)
	}
	holder, _, _ := strings.Cut(string(text), "\n")
	return holder == run.ID, nil
}

func (r *Runner) holder(itemID string) string {
	text, err := os.ReadFile(r.lockPath(itemID))
	lines := strings.Split(string(text), "\n")
	if err != nil || len(lines) < 3 {
		return "unknown run"
	}
	return fmt.Sprintf("run %s of rule %s in %s", lines[0], lines[1], lines[2])
}

// processGroup returns the group of the command.
func (r *Runner) processGroup(runID string) (int, bool) {
	text, err := os.ReadFile(filepath.Join(r.runDir(runID), pidFile))
	if err != nil {
		return 0, false
	}
	return procs.Parse(string(text))
}
