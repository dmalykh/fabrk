package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/pkg/flock"
)

func (w *world) fabrk(args ...string) string {
	w.t.Helper()
	output, err := w.command(fabrk, args...).CombinedOutput()
	require.NoError(w.t, err, string(output))
	return string(output)
}

func (w *world) worksOn(dir string) bool {
	held, err := flock.Held(filepath.Join(w.root, dir, ".fabrk", "run.lock"))
	require.NoError(w.t, err)
	return held
}

func TestServiceNoticesAddAndRemove(t *testing.T) {
	w := newWorld(t)
	w.project("one", rule("work", "writer", claude("one")), `[{"id":"a"}]`)
	w.project("two", rule("work", "writer", claude("two")), `[{"id":"b"}]`)
	p := w.start() // nothing is added yet, and this is not a project
	time.Sleep(quiet)

	w.fabrk("add", "--dir", "one")
	w.eventually(func() bool { return strings.Join(w.log("end"), " ") == "end one-a" })
	w.fabrk("add", "--dir", "two")
	w.eventually(func() bool { return len(w.log("end")) == 2 })

	w.fabrk("remove", "--dir", "one")
	w.eventually(func() bool { return !w.worksOn("one") })
	w.write("one/items.json", `[{"id":"a"},{"id":"c"}]`)
	w.write("two/items.json", `[{"id":"b"},{"id":"d"}]`)
	w.waitLog("end", 3)
	time.Sleep(quiet)
	assert.Equal(t, []string{"end one-a", "end two-b", "end two-d"}, w.log("end"))

	require.NoError(t, p.Process.Signal(os.Interrupt))
	require.NoError(t, p.Wait())
	assert.Contains(t, p.out.String(), "no directories added")
}

func TestServiceGoesOnWithABrokenProject(t *testing.T) {
	w := newWorld(t)
	good := rule("work", "writer", claude("run"))
	w.project("bad", good+"\nwen = 1", `[{"id":"a"}]`)
	w.project("good", good, `[{"id":"b"}]`)
	w.fabrk("add", "--dir", "bad", "--dir", "good")
	p := w.start()
	w.waitLog("end", 1)
	assert.Equal(t, []string{"end run-b"}, w.log("end"))
	w.write("bad/rules.hcl", head+good)
	w.waitLog("end", 2)

	require.NoError(t, p.Process.Signal(os.Interrupt))
	require.NoError(t, p.Wait())
	assert.Equal(t, 1, strings.Count(p.out.String(), `"wen"`), "the same error is shown once")
}

func TestServiceRunsOnce(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("run")), `[{"id":"a"}]`)
	w.fabrk("add", "--dir", "p")
	w.start()
	w.waitLog("end", 1)
	output, err := w.command(fabrk, "start", "--foreground").CombinedOutput()
	require.Error(t, err)
	assert.Contains(t, string(output), "already running")
}
