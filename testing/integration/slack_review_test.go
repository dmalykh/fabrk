package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// example copies an example, with fakes of its programs before the usual ones.
func (w *world) example(name string, change ...string) {
	w.t.Helper()
	bin, err := filepath.Abs(filepath.Join("testdata", name))
	require.NoError(w.t, err)
	w.bin = bin + ":"
	require.NoError(w.t, os.CopyFS(filepath.Join(w.root, name), os.DirFS(filepath.Join("..", "..", "examples", name))))
	config, err := os.ReadFile(filepath.Join("..", "..", "examples", name, "fabrk.hcl"))
	require.NoError(w.t, err)
	w.write(name+"/fabrk.hcl", strings.NewReplacer(change...).Replace(string(config)))
}

func TestSlackReviewExample(t *testing.T) {
	w := newWorld(t)
	w.example("slack-review",
		`"OWNER"`, `"my-org"`, `"U0123456789"`, `"UANN"`,
		`"1m"`, `"300ms"`, `remind_after = ["2h", "24h"]`, `every = "300ms"`)
	w.write("slack-review/secret.vars", "slack_token = \"s-token\"\nreviewer_token = \"r-token\"\n")
	w.write("fake/history-1.json", `{"ok": true, "response_metadata": {"next_cursor": "next"}, "messages": [
	  {"ts": "5.1", "user": "UBOB", "text": "please <https://github.com/my-org/api/pull/1/files|this> and <https://github.com/my-org/api/pull/2>"},
	  {"ts": "4.1", "user": "UBOB", "text": "<https://github.com/other/api/pull/7>"},
	  {"ts": "3.9", "bot_id": "B1", "text": "<https://github.com/my-org/api/pull/8>"}]}`)
	w.write("fake/history-2.json", `{"ok": true, "messages": [
	  {"ts": "3.1", "user": "UBOB", "text": "old <https://github.com/my-org/api/pull/1>"},
	  {"ts": "2.1", "user": "UBOB", "text": "<https://github.com/my-org/api/pull/3>"},
	  {"ts": "1.1", "user": "UBOB"}]}`)
	w.write("fake/replies.json", `{"ok": true, "messages": [{"ts": "9.1", "user": "UBOT", "text": "?"}, {"ts": "9.2", "user": "UBOB", "text": "v1"}]}`)
	w.start("slack-review")
	w.reads("fake/posts", `{"channel":"C0123456789","text":"<@UANN> *api#2* https://github.com/my-org/api/pull/2\nv1 or &lt;v2&gt;?\n_Answer in this thread._"}`+"\n")
	w.eventually(func() bool { return strings.Count(w.history("slack-review"), "exit 0") == 3 }, "1 and its mark, and 3")
	approved := `repos/my-org/api/pulls/1/reviews {"commit_id":"abc1","body":"Good","event":"APPROVE"}` + "\n"
	w.reads("fake/reviews", approved)

	w.write("fake/replies.json", `{"ok": true, "messages": [{"ts": "9.1", "user": "UBOT", "text": "?"}, {"ts": "9.3", "user": "UANN", "text": "&lt;Use v2&gt; &amp; go"}]}`)
	w.reads("fake/reviews", approved+`repos/my-org/api/pulls/2/reviews {"commit_id":"abc2","body":"The owner wants v2","event":"COMMENT"}`+"\n")
	w.reads("fake/reactions", "timestamp=5.1 -d name=white_check_mark\ntimestamp=5.1 -d name=speech_balloon\n")
	assert.NotContains(t, w.status("slack-review"), "stuck")
}
