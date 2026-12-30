package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const byHand = `
trigger "tasks" {
  driver   = "manual"
  identity = identity.writer
  every    = "1h"
}
rule "do" {
  trigger  = trigger.tasks
  identity = identity.writer
  workdir  = "."
  run      = <<-EOT
    jq -r .title <<<"$FABRK_ITEM" >> titles && claude ${item.id}
  EOT
}
`

// A task starts at once although the next poll is an hour away, once, and also from the screen.
func TestTaskByHand(t *testing.T) {
	w := newWorld(t)
	w.project("p", byHand, `[]`)
	w.fabrk("add", "p")
	w.fabrk("start")
	t.Cleanup(func() { _ = w.command(fabrk, "stop").Run() })
	w.eventually(func() bool { return w.worksOn("p") }, "the service")
	const text = "Fix `whoami` $(id) \"it\""
	w.fabrk("task", text)
	w.waitLog("end", 1)

	s := w.openScreen()
	s.waitFor("New task")
	s.press("n")
	s.waitFor("New task for p/tasks")
	s.press("From the screen\r")
	w.waitLog("end", 2)
	s.press(":q\r")
	s.leavesTheTerminalClean()

	titles, err := os.ReadFile(filepath.Join(w.root, "p", "titles"))
	require.NoError(t, err)
	assert.Equal(t, text+"\nFrom the screen\n", string(titles))

	w.fabrk("stop")
	w.fabrk("start")
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 2, "finished tasks do not run again")
}
