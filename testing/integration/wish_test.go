package integration

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestCommandsWhileItRuns(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("build", "writer", "retries = 0\n  max_parallel = 5\n"+`
  run = <<-EOT
    claude build-${item.id}
    jq -r '.[-1].answer // empty' "$FABRK_ANSWERS" >> notes
  EOT`), `[{"id":"old"}]`)
	assert.Contains(t, w.fabrk("done", "--all", filepath.Join(w.root, "p")), "marked as done")
	w.hold()
	w.start("p")
	w.write("p/items.json", `[{"id":"old"},{"id":"a"}]`)
	w.waitLog("start", 1)
	w.waitReport("p", "a build running") // the first report can be older than the item
	w.fabrk("skip", "a")
	w.waitReport("p", "a build skipped")
	w.fabrk("pause")
	w.letGo()
	w.fabrk("unskip", "a")
	w.waitReport("p", "a build paused")
	time.Sleep(quiet)
	assert.Equal(t, []string{"start build-a"}, w.log("start"), "the old one was done before the start")
	w.fabrk("resume")
	w.waitReport("p", "a build done")
	w.fabrk("retry", "a", "--note", "now with (B)")
	w.reads("p/notes", "now with (B)\n")
}
