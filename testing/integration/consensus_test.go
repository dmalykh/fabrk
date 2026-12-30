package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConsensus asks three at once. One of them always fails, and the last rule goes on with the other two.
func TestConsensus(t *testing.T) {
	w := newWorld(t)
	rules := "max_parallel = 6\n" +
		rule("decide", "writer", `
  when = alltrue([for r in runs.ask : r.ended]) && length([for r in runs.ask : r if r.ok]) >= 2
  run  = "claude decide-${item.id}; cp $FABRK_RUNS seen.json"`) +
		rule("triage", "writer", `run = "echo '{\"route\": \"consensus\", \"question\": \"A or B?\"}'"`) +
		rule("ask", "writer", `
  for_each = { one = "0", two = "0", bad = "1" }
  retries  = 0
  when     = runs.triage.result.route == "consensus"
  run      = "claude ${each.key}-${item.id}; echo answer of ${each.key}; exit ${each.value}"`)
	w.project("p", rules, `[{"id":"a"}]`)
	w.hold()
	w.start("p")
	w.waitLog("start", 3)
	assert.ElementsMatch(t, []string{"start one-a", "start two-a", "start bad-a"}, w.log(""), "all at the same time")
	w.letGo()
	w.eventually(func() bool { return len(w.log("end")) == 4 })
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 4, "nothing runs twice")
	seen, err := os.ReadFile(filepath.Join(w.root, "p", "seen.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{
	  "triage": {"ok": true, "ended": true, "result": {"route": "consensus", "question": "A or B?"}},
	  "ask": {"one": {"ok": true, "ended": true, "result": "answer of one"}, "two": {"ok": true, "ended": true, "result": "answer of two"}, "bad": {"ok": false, "ended": true, "result": null}}
	}`, string(seen))
	w.waitReport("p", "a ask[bad] stuck") // the last end needs one more poll
}
