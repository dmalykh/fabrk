// Package integration tests the built program with a fake claude.
package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	soon  = 20 * time.Second
	quiet = 2500 * time.Millisecond // two rounds of the loop
)

var fabrk, fakes string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		dir, err := os.MkdirTemp("", "fabrk")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		fabrk = filepath.Join(dir, "fabrk")
		if output, err := exec.Command("go", "build", "-buildvcs=false", "-race", "-o", fabrk, "../../cmd/fabrk").CombinedOutput(); err != nil {
			panic(string(output))
		}
		if fakes, err = filepath.Abs("testdata/bin"); err != nil {
			panic(err)
		}
		return m.Run()
	}())
}

// world is a home folder with projects, and a folder where the fake claude writes.
type world struct {
	t    *testing.T
	root string
	fake string
	// bin has fakes that stand before the usual ones.
	bin string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	w := &world{t: t, root: root, fake: filepath.Join(root, "fake")}
	require.NoError(t, os.Mkdir(w.fake, 0o700))
	found, err := w.command("bash", "-c", "command -v claude").Output()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(fakes, "claude"), strings.TrimSpace(string(found)), "never start the real claude")
	return w
}

func (w *world) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = w.root
	cmd.Env = []string{
		"PATH=" + w.bin + fakes + ":/usr/bin:/bin", "HOME=" + w.root, "FAKE_DIR=" + w.fake, "GORACE=atexit_sleep_ms=0",
		"FABRK_VAR_writer=w-token", "FABRK_VAR_reviewer=r-token",
	}
	return cmd
}

func (w *world) write(path, text string) {
	w.t.Helper()
	path = filepath.Join(w.root, path)
	require.NoError(w.t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(w.t, os.WriteFile(path+".tmp", []byte(text), 0o600))
	require.NoError(w.t, os.Rename(path+".tmp", path))
}

const head = `
retry_pauses = ["200ms"]
close_after  = "200ms"
variable "writer" {
  sensitive = true
}
variable "reviewer" {
  sensitive = true
}
identity "writer" {
  env = { GH_TOKEN = var.writer }
}
identity "reviewer" {
  env = { GH_TOKEN = var.reviewer }
}
trigger "items" {
  id       = item.id
  identity = identity.writer
  every    = "200ms"
  command  = "cat items.json"
}
`

func rule(name, identity, lines string) string {
	return fmt.Sprintf(`
rule "%s" {
  trigger  = trigger.items
  identity = identity.%s
  workdir  = "."
  %s
}
`, name, identity, lines)
}

func claude(tag string) string { return `run = "claude ` + tag + `-${item.id}"` }

// project writes a project with its items.
func (w *world) project(name, rules, items string) {
	w.write(name+"/items.json", items)
	w.write(name+"/rules.hcl", head+rules)
}

type process struct {
	*exec.Cmd
	out *bytes.Buffer
}

// start adds the directories and works in the foreground.
func (w *world) start(dirs ...string) *process {
	w.t.Helper()
	if len(dirs) > 0 {
		w.fabrk(append([]string{"add"}, dirs...)...)
	}
	p := &process{Cmd: w.command(fabrk, "start", "--foreground"), out: &bytes.Buffer{}}
	p.Stdout, p.Stderr = p.out, p.out
	require.NoError(w.t, p.Start())
	w.t.Cleanup(func() {
		_ = p.Process.Kill()
		_ = p.Wait()
		w.endRuns()
	})
	return p
}

// endRuns lets every fake claude end, and waits until its wrapper wrote the exit code. Nothing may write while the folder is deleted.
func (w *world) endRuns() {
	_ = os.Remove(filepath.Join(w.fake, "hold"))
	for deadline := time.Now().Add(soon); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		runs, _ := filepath.Glob(filepath.Join(w.root, "*", ".fabrk", "runs", "*"))
		if lo.EveryBy(runs, func(run string) bool { _, err := os.Stat(filepath.Join(run, "exit")); return err == nil }) {
			return
		}
	}
}

func (w *world) hold() { w.write("fake/hold", "") }

func (w *world) letGo() {
	w.t.Helper()
	require.NoError(w.t, os.Remove(filepath.Join(w.fake, "hold")))
}

// log returns the lines of the fake claude, each as "start review-a".
func (w *world) log(kind string) []string {
	text, _ := os.ReadFile(filepath.Join(w.fake, "log"))
	return lo.FilterMap(strings.Split(string(text), "\n"), func(line string, _ int) (string, bool) {
		parts := strings.Fields(line)
		if len(parts) != 3 || !strings.HasPrefix(line, kind) {
			return "", false
		}
		return parts[0] + " " + parts[2], true
	})
}

func (w *world) waitLog(kind string, count int) {
	w.t.Helper()
	w.eventually(func() bool { return len(w.log(kind)) >= count }, "%d of %q in the log", count, kind)
}

func (w *world) eventually(condition func() bool, args ...any) {
	w.t.Helper()
	require.Eventually(w.t, condition, soon, 20*time.Millisecond, args...)
}

func (w *world) waitReport(dir, want string) {
	w.t.Helper()
	w.eventually(func() bool { return strings.Contains(w.status(dir), want) }, "%q in the report", want)
}

// status is what the last report says, one line per item and rule.
func (w *world) status(dir string) string {
	text, err := os.ReadFile(filepath.Join(w.root, dir, ".fabrk", "report.json"))
	if err != nil {
		return ""
	}
	var report model.Report
	require.NoError(w.t, json.Unmarshal(text, &report))
	lines := lo.Map(report.Verdicts, func(verdict model.Verdict, _ int) string {
		return strings.Join([]string{verdict.ItemID, verdict.Rule, string(verdict.State), verdict.Why}, " ")
	})
	return "configuration error: " + report.ConfigError + "\n" + strings.Join(lines, "\n")
}

func (w *world) history(dir string) string {
	text, _ := os.ReadFile(filepath.Join(w.root, dir, ".fabrk", "events.jsonl"))
	return string(text)
}

func (w *world) waitHistory(dir, text string) {
	w.t.Helper()
	w.eventually(func() bool { return strings.Contains(w.history(dir), text) }, "%q in the history", text)
}

// noOverlap: a start is always followed by its end.
func (w *world) noOverlap() {
	w.t.Helper()
	all := w.log("")
	for index, line := range all {
		assert.Equal(w.t, index%2 == 0, strings.HasPrefix(line, "start"), "%v", all)
	}
}

func TestKillAndRestart(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")+"\nretries = 0"), `[{"id":"a"}]`)
	w.hold()
	w.write("fake/code", "7")
	first := w.start("p")
	w.waitLog("start", 1)
	require.NoError(t, first.Process.Kill())
	_ = first.Wait()

	w.start("p")
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 1, "the running command is found again")
	w.letGo()
	w.waitHistory("p", "exit 7")
	time.Sleep(quiet)
	assert.Equal(t, []string{"start work-a", "end work-a"}, w.log(""))
}

func TestEndsWhileFabrkIsDown(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")), `[{"id":"a"}]`)
	w.hold()
	first := w.start("p")
	w.waitLog("start", 1)
	require.NoError(t, first.Process.Kill())
	_ = first.Wait()
	w.letGo()
	w.waitLog("end", 1)
	w.start("p")
	w.waitHistory("p", "exit 0")
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 1)
}

func TestCommentDuringRun(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")+"\nkey = item.comment"), `[{"id":"a","comment":1}]`)
	w.hold()
	w.start("p")
	w.waitLog("start", 1)
	w.write("p/items.json", `[{"id":"a","comment":2}]`)
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 1)
	w.letGo()
	w.waitLog("end", 2)
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 2)
	w.noOverlap()
}

func TestThreeCommentsOneRun(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")+"\nkey = item.last_comment"), `[{"id":"a","comments":[1,2,3],"last_comment":3}]`)
	w.start("p")
	w.waitLog("end", 1)
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 1)
}

func TestTwoRulesAndTwoConfigsOneItem(t *testing.T) {
	w := newWorld(t)
	w.project("one", rule("first", "writer", claude("first"))+rule("second", "writer", claude("second")), `[{"id":"a"}]`)
	w.project("two", rule("third", "writer", claude("third")), `[{"id":"a"}]`)
	w.hold()
	w.start("one", "two")
	w.waitLog("start", 1)
	time.Sleep(quiet)
	require.Len(t, w.log("start"), 1)
	other := "two"
	if strings.Contains(w.log("start")[0], "third") {
		other = "one"
	}
	w.eventually(func() bool { return strings.Contains(w.status(other), "waits") })
	assert.Regexp(t, `a \w+ waits .*`+w.root, w.status(other), "it names who has the item")
	w.letGo()
	w.waitLog("end", 3)
	w.noOverlap()
}

func TestKilledRunStartsAgain(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")+"\nretries = 1"), `[{"id":"a"}]`)
	w.hold()
	w.start("p")
	for count := range 2 {
		w.waitLog("start", count+1)
		text, err := os.ReadFile(filepath.Join(w.fake, "pid"))
		require.NoError(t, err)
		pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
		require.NoError(t, err)
		require.NoError(t, syscall.Kill(pid, syscall.SIGKILL))
	}
	w.waitHistory("p", `"stuck"`)
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 2)
	assert.Regexp(t, `a work stuck failed 2 times`, w.status("p"))
}

func TestInteractive(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")+"\ninteractive = true\ndone_when = item.done\nstop = \"touch stopped-${run.id}\""), `[{"id":"a","done":false}]`)
	w.start("p")
	w.waitLog("end", 1) // closed too early, with exit code 0
	w.hold()
	w.eventually(func() bool { return len(w.log("start")) == len(w.log("end"))+1 }, "it starts again and stays open")
	assert.Contains(t, w.history("p"), "exit 0")

	w.write("p/items.json", `[{"id":"a","done":true}]`)
	w.waitHistory("p", "done_when is true")
	stopped, err := filepath.Glob(filepath.Join(w.root, "p", "stopped-*"))
	require.NoError(t, err)
	assert.Len(t, stopped, 1)
	starts := len(w.log("start"))
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), starts)
}

func TestOwnIdentityOnly(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("review", "reviewer", claude("review")), `[{"id":"a"}]`)
	p := w.start("p")
	w.waitLog("end", 1)
	files, err := filepath.Glob(filepath.Join(w.fake, "env.*"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	text, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(text), "GH_TOKEN=r-token")
	assert.NotContains(t, string(text), "w-token")
	assert.NotContains(t, string(text), "FABRK_VAR_")

	require.NoError(t, p.Process.Signal(os.Interrupt))
	require.NoError(t, p.Wait())
	assert.NotContains(t, p.out.String(), "-token")
}

func TestWaitingChain(t *testing.T) {
	w := newWorld(t)
	rules := rule("work", "writer", claude("work")+"\nwhen = item.ready && length(item.blocked_by) == 0")
	w.project("p", rules, `[
	  {"id":"a","ready":true,"blocked_by":["b"]}, {"id":"b","ready":true,"blocked_by":["c"]},
	  {"id":"c","ready":true,"blocked_by":[]}, {"id":"d","ready":false,"blocked_by":["a"]}]`)
	w.start("p")
	w.waitLog("end", 1)
	w.eventually(func() bool { return strings.Contains(w.status("p"), "waits") })
	table := w.status("p")
	assert.Regexp(t, `a work waits length\(item.blocked_by\) == 0   \[item.blocked_by = \["b"\]\]`, table)
	assert.Regexp(t, `b work waits length\(item.blocked_by\) == 0   \[item.blocked_by = \["c"\]\]`, table)
	assert.Regexp(t, `d work no match`, table)

	w.write("p/items.json", `[{"id":"a","ready":true,"blocked_by":["b"]},{"id":"b","ready":true,"blocked_by":[]}]`)
	w.waitLog("end", 2)
	assert.Equal(t, []string{"start work-c", "start work-b"}, w.log("start"))
	assert.Contains(t, w.history("p"), "waits: length(item.blocked_by) == 0")
}

func TestReloadWhileRunning(t *testing.T) {
	w := newWorld(t)
	first := rule("first", "writer", claude("first")+"\nwhen = item.id == \"a\"")
	w.project("p", first, `[{"id":"a"},{"id":"b"}]`)
	w.hold()
	w.start("p")
	w.waitLog("start", 1)

	w.write("p/rules.hcl", head+first+"\nwen = 1")
	w.eventually(func() bool { return strings.Contains(w.status("p"), "configuration error: rules.hcl:") })

	w.write("p/rules.hcl", head+first+rule("second", "writer", claude("second")+"\nwhen = item.id == \"b\""))
	w.waitLog("start", 2)
	assert.Equal(t, []string{"start first-a", "start second-b"}, w.log(""), "the first run is not touched")
	w.eventually(func() bool { return !strings.Contains(w.status("p"), "configuration error: rules") })
}

func TestCtrlCLeavesRuns(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")), `[{"id":"a"}]`)
	w.hold()
	p := w.start("p")
	w.waitLog("start", 1)
	require.NoError(t, p.Process.Signal(os.Interrupt))
	require.NoError(t, p.Wait(), "exit code 0")
	assert.Contains(t, p.out.String(), "1 command is still running")
	assert.Empty(t, w.log("end"))
	w.letGo()
	w.waitLog("end", 1)
}
