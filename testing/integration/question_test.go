package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// asks is a rule that asks once and writes down the answer.
func asks(lines string) string {
	return rule("build", "writer", lines+`
  run = <<-EOT
    claude build-${item.id}
    if [ "$(jq length "$FABRK_ANSWERS")" = 0 ]; then echo 'A or B?' > "$FABRK_QUESTION"; exit; fi
    jq -r '.[-1].answer' "$FABRK_ANSWERS" >> answers
  EOT`)
}

func (w *world) reads(path, want string) {
	w.t.Helper()
	w.eventually(func() bool {
		text, _ := os.ReadFile(filepath.Join(w.root, path))
		return string(text) == want
	}, "%s in %s", want, path)
}

func TestAnswerInTheTerminal(t *testing.T) {
	w := newWorld(t)
	w.project("p", asks("")+rule("later", "writer", claude("later")), `[{"id":"a"}]`)
	first := w.start("p")
	w.eventually(func() bool { return regexp.MustCompile(`a build asks A or B\?`).MatchString(w.status("p")) })
	require.NoError(t, first.Process.Kill())
	_ = first.Wait()
	list := w.fabrk("answer")
	id := regexp.MustCompile(`(?m)^([a-z0-9]{12})  p/a  build  asked`).FindStringSubmatch(list)
	require.NotNil(t, id, list)
	assert.Contains(t, list, "\n  A or B?\n")
	assert.Contains(t, w.fails("answer", "nope", "x"), "no open question has this id")

	w.start()
	time.Sleep(quiet)
	assert.Equal(t, []string{"start build-a"}, w.log("start"), "it waits, also after a restart, and holds the other rule")
	assert.Contains(t, w.fabrk("answer", id[1], "take $(id) 'B'"), "answered, build goes on with p/a")
	w.reads("p/answers", "take $(id) 'B'\n")
	w.eventually(func() bool { return slices.Contains(w.log("end"), "end later-a") })
	assert.Contains(t, w.fabrk("answer"), "no open questions")
}

func TestAnswerThroughCommands(t *testing.T) {
	w := newWorld(t)
	w.project("p", asks("ask = channel.owner")+`
channel "owner" {
  identity = identity.writer
  every    = "200ms"
  send     = "tee asked.json | jq -r .item.id"
  receive  = "jq -c 'map({id, answer: (\"for \" + .sent)})' > all; [ ! -e replied ] || cat all"
}
`, `[{"id":"a"}]`)
	w.start("p")
	w.eventually(func() bool { _, err := os.Stat(filepath.Join(w.root, "p", "all")); return err == nil })
	assert.Len(t, w.log("start"), 1)
	w.write("p/replied", "")
	w.reads("p/answers", "for a\n")
	time.Sleep(quiet)
	assert.Len(t, w.log("start"), 2)
}

func TestRuleThatOnlyAsksAndRuleThatGaveUp(t *testing.T) {
	w := newWorld(t)
	w.project("p", `
rule "close" {
  trigger  = trigger.items
  when     = !item.busy
  question = "Close ${item.id}, it's (really) done"
}
`+rule("build", "writer", `
  ask     = channel.owner
  retries = 0
  run     = "jq -r '.[-1].answer // empty' \"$FABRK_ANSWERS\" >> answers; [ -s answers ]"
`)+`
channel "owner" {
  identity = identity.writer
  every    = "200ms"
  send     = "jq -r .question >> asked"
  receive  = "[ ! -e replied ] || jq -c 'map({id, answer: \"again\"})'"
}
`, `[{"id":"a","busy":false}]`)
	assert.Contains(t, w.fabrk("validate", filepath.Join(w.root, "p")), "close   only asks   when !item.busy")
	w.start("p")
	w.eventually(func() bool {
		text, _ := os.ReadFile(filepath.Join(w.root, "p", "asked"))
		return regexp.MustCompile(`^build gave up: failed 1 times, .*exit 1. An answer here starts it again.\n$`).Match(text)
	}, "the channel hears that the rule gave up")
	assert.Regexp(t, `(?s)p/a  close  asked.*Close a, it's \(really\) done`, w.fabrk("answer"))
	w.write("p/replied", "")
	w.reads("p/answers", "again\n")
	w.write("p/items.json", `[{"id":"a","busy":true}]`)
	w.eventually(func() bool { return regexp.MustCompile("no open questions").MatchString(w.fabrk("answer")) })
}

func TestOldConfiguration(t *testing.T) {
	w := newWorld(t)
	w.write("old/fabrk.hcl", "source \"x\" {}\non_stuck = \"x\"\n")
	text := w.fails("validate", filepath.Join(w.root, "old"))
	assert.Contains(t, text, "source is now called trigger")
	assert.Contains(t, text, "on_stuck does not exist any more")
}
