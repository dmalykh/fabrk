package integration

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStatusFile(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("build", "writer", `
  run = <<-EOT
    claude build-${item.id}
    [ -n "$FABRK_SESSION" ] || { echo '{"session": "s1"}' > "$FABRK_STATUS"; exit 1; }
    [ "$(jq -r .ready <<<"$FABRK_ITEM")" = true ] || { echo '{"not_ready": "no design"}' > "$FABRK_STATUS"; exit; }
    echo "$FABRK_SESSION" > session
  EOT`), `[{"id":"a","ready":false}]`)
	w.start("p")
	w.eventually(func() bool {
		return regexp.MustCompile(`a build retry at .*not ready: no design`).MatchString(w.status("p"))
	})
	assert.Len(t, w.log("start"), 2)
	w.write("p/items.json", `[{"id":"a","ready":true}]`)
	w.reads("p/session", "s1\n")
}
