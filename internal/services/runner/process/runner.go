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
	"unicode"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/flock"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
	"github.com/dmalykh/fabrk/pkg/procs"
)

const (
	runFile      = "run.json"
	pidFile      = "pid"
	exitFile     = "exit"
	stdoutFile   = "stdout"
	stderrFile   = "stderr"
	outputFile   = "output"
	runsFile     = "runs.json"
	questionFile = "question"
	answersFile  = "answers.json"
	statusFile   = "status.json"
	stopFile     = "stop" // until when the wrapper waits for the rest of the command

	itemVariable       = "FABRK_ITEM"
	maxVariable        = 128 * 1024 // Linux: name, value and the final zero byte
	defaultStopGrace   = 10 * time.Second
	stopCommandTimeout = time.Minute
	pidDelay           = 2 * time.Second // the wrapper writes the pid file right after its start
	pollPause          = 20 * time.Millisecond
	maxErrorOutput     = 500
	maxResult          = 1 << 20  // bytes
	maxQuestion        = 16 << 10 // bytes
	maxNote            = 16 << 10 // too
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
		return fmt.Errorf("%w: it has %d bytes, the trigger should print fewer fields", core.ErrItemTooLarge, len(run.Item))
	}
	if info, err := os.Stat(run.Workdir); err != nil || !info.IsDir() {
		return fmt.Errorf("the workdir %s does not exist", run.Workdir)
	}
	for _, dir := range []string{r.cfg.LocksDir, r.cfg.RunsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("start a run: %w", err)
		}
	}

	lock, ok, err := r.lockItem(run)
	if err != nil {
		return fmt.Errorf("start a run: %w", err)
	}
	if !ok {
		return fmt.Errorf("%w: %s", core.ErrLocked, r.holder(run.ItemID))
	}
	locks := []*os.File{lock}
	if isEntry(run) {
		own, ok, err := flock.Try(r.runLock(run))
		if err != nil || !ok {
			return errors.Join(lo.Ternary(err == nil, core.ErrLocked, err), lock.Close())
		}
		locks = append(locks, own)
	}
	err = r.startWrapper(run, identity, locks)
	for _, lock := range locks {
		err = errors.Join(err, lock.Close())
	}
	if err != nil {
		return fmt.Errorf("start a run: %w", errors.Join(err, os.RemoveAll(r.runDir(run.ID))))
	}
	r.logger.DebugContext(ctx, "run started", "run", run.ID, "rule", run.Rule, "item", run.ItemID)
	return nil
}

// isEntry says if the run is for one entry of a for_each.
func isEntry(run model.Run) bool {
	_, entry := model.SplitRule(run.Rule)
	return entry != ""
}

// lockItem takes the lock of the item. The entries of one for_each share it, and everybody else stays out.
func (r *Runner) lockItem(run model.Run) (lock *os.File, ok bool, err error) {
	if !isEntry(run) {
		return flock.Try(r.lockPath(run.ItemID))
	}
	group, _ := model.SplitRule(run.Rule)
	return flock.TryShared(r.lockPath(run.ItemID), r.lockText(run.ID, group), func(text string) bool {
		_, owner, _ := strings.Cut(text, "\n")
		_, wanted, _ := strings.Cut(r.lockText(run.ID, group), "\n")
		return owner == wanted
	})
}

func (r *Runner) lockText(runID, rule string) string {
	return fmt.Sprintf("%s\n%s\n%s\n", runID, rule, filepath.Dir(filepath.Dir(r.cfg.RunsDir)))
}

// startWrapper hands the locks over to a new wrapper process. The last one belongs to this run alone.
func (r *Runner) startWrapper(run model.Run, identity model.Identity, locks []*os.File) error {
	own := locks[len(locks)-1]
	if err := own.Truncate(0); err != nil {
		return err
	}
	if _, err := own.WriteString(r.lockText(run.ID, run.Rule)); err != nil {
		return err
	}
	if err := os.Mkdir(r.runDir(run.ID), 0o700); err != nil {
		return err
	}
	if err := jsonfile.Write(filepath.Join(r.runDir(run.ID), runFile), run); err != nil {
		return err
	}
	if run.Runs != nil {
		if err := jsonfile.Write(filepath.Join(r.runDir(run.ID), runsFile), run.Runs); err != nil {
			return err
		}
	}
	if err := jsonfile.Write(filepath.Join(r.runDir(run.ID), answersFile), append([]model.Said{}, run.Said...)); err != nil { // an empty list is no null
		return err
	}
	wrapper := exec.Command(r.cfg.Exe, "wrap", r.runDir(run.ID))
	wrapper.Env = r.environ(run, identity)
	wrapper.ExtraFiles = locks
	wrapper.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := wrapper.Start(); err != nil {
		return err
	}
	go func() { _ = wrapper.Wait() }() // leaves no zombie; the result is in the run folder
	return nil
}

func (r *Runner) environ(run model.Run, identity model.Identity) []string {
	environ := append(identity.Environ(r.cfg.Environ),
		itemVariable+"="+string(run.Item),
		"FABRK_RUN_ID="+run.ID,
		"FABRK_RULE="+run.Rule,
		"FABRK_OUTPUT="+filepath.Join(r.runDir(run.ID), outputFile),
		"FABRK_QUESTION="+filepath.Join(r.runDir(run.ID), questionFile),
		"FABRK_ANSWERS="+filepath.Join(r.runDir(run.ID), answersFile),
		"FABRK_STATUS="+filepath.Join(r.runDir(run.ID), statusFile),
		"FABRK_SESSION="+run.Session,
	)
	runs := filepath.Join(r.runDir(run.ID), runsFile)
	if _, err := os.Stat(runs); err == nil {
		environ = append(environ, "FABRK_RUNS="+runs)
	}
	return environ
}

// Status looks at the lock first and then at the exit code. The other order would report a run that ends in between as lost.
func (r *Runner) Status(ctx context.Context, run model.Run) (model.RunStatus, error) {
	running, err := r.holdsLock(run)
	if err != nil {
		return model.RunStatus{}, err
	}
	note, problem := r.note(run.ID)
	if running {
		return model.RunStatus{State: model.RunRunning, Note: note, NoteProblem: problem}, nil
	}
	code, ended, err := r.exitCode(run.ID)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, strconv.ErrSyntax) { // a crash of the computer can leave an empty file
		r.stopLeftover(ctx, run)
		return model.RunStatus{State: model.RunLost, Note: note, NoteProblem: problem}, nil
	}
	if err != nil {
		return model.RunStatus{}, fmt.Errorf("status of run %s: %w", run.ID, err)
	}
	question, err := r.question(run.ID)
	if err != nil {
		return model.RunStatus{}, fmt.Errorf("question of run %s: %w", run.ID, err)
	}
	return model.RunStatus{State: model.RunExited, Code: code, Ended: ended, Question: question, Note: note, NoteProblem: problem}, nil
}

// question is what the run asked, or empty. A person has to read it, so a very long one is cut.
func (r *Runner) question(runID string) (string, error) {
	text, err := os.ReadFile(filepath.Join(r.runDir(runID), questionFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	question := strings.TrimSpace(strings.ToValidUTF8(string(text[:min(len(text), maxQuestion)]), ""))
	if len(text) > maxQuestion {
		question += " …"
	}
	return question, nil
}

// note is what the command says about its run. It may write the file while this reads it, so a file that cannot be read is no error.
func (r *Runner) note(runID string) (note *model.Note, problem string) {
	text, err := os.ReadFile(filepath.Join(r.runDir(runID), statusFile))
	switch {
	case errors.Is(err, fs.ErrNotExist), err == nil && len(bytes.TrimSpace(text)) == 0:
		return nil, ""
	case err != nil:
		return nil, err.Error()
	case len(text) > maxNote:
		return nil, fmt.Sprintf("it is larger than %d KB", maxNote>>10)
	}
	if err := json.Unmarshal(text, &note); err != nil {
		return nil, err.Error()
	}
	if note == nil { // it says null
		return nil, ""
	}
	note.NotReady, note.Progress, note.Session = strings.TrimSpace(note.NotReady), strings.TrimSpace(note.Progress), strings.TrimSpace(note.Session)
	if strings.ContainsFunc(note.Session, unicode.IsControl) {
		return nil, "session has a character that no variable can have"
	}
	if note.Usage != nil && *note.Usage < 0 {
		return nil, "usage is less than zero"
	}
	return note, ""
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
		_ = syscall.Kill(-group, syscall.SIGKILL) // also when only the first process of the command ended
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
	// The first process can end before the others, so the wrapper keeps the lock until all of them did.
	until := time.Now().Add(r.cfg.StopGrace).Format(time.RFC3339Nano)
	stopErr = errors.Join(stopErr, writeFile(r.runDir(run.ID), stopFile, until))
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
		return fmt.Errorf("stop command of run %s: %w: %s", run.ID, err, lastWords(output.String()))
	}
	return nil
}

// lastWords is the end of a text. It begins with a whole word, because nobody finds a part of a secret later.
func lastWords(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= maxErrorOutput {
		return text
	}
	_, rest, _ := strings.Cut(text[len(text)-maxErrorOutput:], " ")
	return rest
}

// Alive says if the command of a run still works. Unlike Status it changes nothing.
func (r *Runner) Alive(_ context.Context, run model.Run) (bool, error) { return r.holdsLock(run) }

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

func (r *Runner) Result(_ context.Context, runID string) (json.RawMessage, error) {
	for _, name := range []string{outputFile, stdoutFile} {
		outputs, err := r.tail(runID, name, maxResult)
		if err != nil {
			return nil, err
		}
		if len(outputs) == 0 {
			continue
		}
		if outputs[0].Cut {
			return nil, fmt.Errorf("it is larger than %d KB", maxResult>>10)
		}
		text := strings.TrimSpace(outputs[0].Text)
		if json.Valid([]byte(text)) {
			return json.RawMessage(text), nil
		}
		return json.Marshal(text)
	}
	return json.RawMessage(`""`), nil
}

func (r *Runner) Prune(ctx context.Context, before time.Time) ([]string, error) {
	runs, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	var removed []string
	var problems []error // one bad folder must not keep all others
	for _, run := range runs {
		status, err := r.Status(ctx, run)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		ended := status.Ended
		if status.State == model.RunLost {
			ended = run.Started
		}
		if status.State == model.RunRunning || !ended.Before(before) {
			continue
		}
		if err := os.RemoveAll(r.runDir(run.ID)); err != nil {
			problems = append(problems, fmt.Errorf("remove run %s: %w", run.ID, err))
			continue
		}
		removed = append(removed, run.ID)
	}
	return removed, errors.Join(problems...)
}

func (r *Runner) runDir(runID string) string { return filepath.Join(r.cfg.RunsDir, runID) }

func (r *Runner) lockPath(itemID string) string {
	sum := sha256.Sum256([]byte(itemID))
	return filepath.Join(r.cfg.LocksDir, hex.EncodeToString(sum[:]))
}

// runLock is the lock that only this run has.
func (r *Runner) runLock(run model.Run) string {
	if isEntry(run) {
		return r.lockPath(run.ItemID + "\x00" + run.Rule)
	}
	return r.lockPath(run.ItemID)
}

// holdsLock: the lock file names the run that has the lock.
func (r *Runner) holdsLock(run model.Run) (bool, error) {
	held, err := flock.Held(r.runLock(run))
	if err != nil || !held {
		return false, err
	}
	text, err := os.ReadFile(r.runLock(run))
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
	group, ok := procs.Parse(string(text))
	return group, ok && group > 1 // a signal to group 1 would reach everything
}
