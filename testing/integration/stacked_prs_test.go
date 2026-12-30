package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := w.command("git", append([]string{"-C", filepath.Join(w.root, dir)}, args...)...)
	output, err := cmd.CombinedOutput()
	require.NoError(w.t, err, "git %v: %s", args, output)
	return strings.TrimSpace(string(output))
}

// stack says for every PR which branch it goes to and which commits GitHub shows in it.
func (w *world) stack() string {
	text, err := os.ReadFile(filepath.Join(w.root, "fake", "prs.json"))
	require.NoError(w.t, err)
	var prs []struct{ HeadRefName, BaseRefName string }
	require.NoError(w.t, json.Unmarshal(text, &prs))
	var lines []string
	for _, pr := range prs {
		commits, _ := exec.Command("git", "--git-dir", filepath.Join(w.fake, "origin"), "log", "--reverse", "--format=%s", pr.BaseRefName+".."+pr.HeadRefName).Output()
		lines = append(lines, pr.BaseRefName+" <- "+pr.HeadRefName+": "+strings.Join(strings.Split(strings.TrimSpace(string(commits)), "\n"), ", "))
	}
	return strings.Join(lines, "\n")
}

func (w *world) waitStack(want ...string) {
	w.t.Helper()
	w.eventually(func() bool { return w.stack() == strings.Join(want, "\n") }, "%v", want)
}

func TestStackedPRsExample(t *testing.T) {
	const (
		two   = `{"number": 12, "title": "Two", "url": "https://github.com/my-org/api/issues/12", "blockedBy": {"nodes": [{"number": 11, "state": "%s", "repository": {"nameWithOwner": "my-org/api"}}]}}`
		three = `{"number": 13, "title": "Three", "url": "https://github.com/my-org/api/issues/13", "blockedBy": {"nodes": [{"number": 12, "state": "OPEN", "repository": {"nameWithOwner": "my-org/api"}}, {"number": 9, "state": "CLOSED", "repository": {"nameWithOwner": "my-org/api"}}]}}`
		one   = `{"number": 11, "title": "One", "url": "https://github.com/my-org/api/issues/11", "blockedBy": {"nodes": []}}`
		four  = `{"number": 14, "title": "Four", "url": "https://github.com/my-org/api/issues/14", "blockedBy": {"nodes": [{"number": 5, "state": "OPEN", "repository": {"nameWithOwner": "my-org/web"}}]}}`
	)
	w := newWorld(t)
	w.example("stacked-prs", `"OWNER/REPO"`, `"my-org/api"`, `"~/work/REPO"`, `"~/checkout"`, `"2m"`, `"200ms"`, "~/fabrk/", "~/")
	w.write("stacked-prs/secret.vars", "writer_token = \"w-token\"\n")
	w.write(".gitconfig", "[user]\n  name = t\n  email = t@example.com\n[init]\n  defaultBranch = main\n")
	w.write("fake/prs.json", "[]")
	w.write("fake/issues.json", "["+strings.Join([]string{three, strings.Replace(two, "%s", "OPEN", 1), one, four}, ",")+"]")
	w.write("seed/list", "start\n")
	w.git("seed", "init", "--quiet")
	w.git("seed", "add", ".")
	w.git("seed", "commit", "--quiet", "-m", "Start")
	w.git(".", "clone", "--quiet", "--bare", "seed", "fake/origin")
	w.git(".", "clone", "--quiet", "fake/origin", "checkout")
	w.git(".", "clone", "--quiet", "fake/origin", "person")
	w.start("stacked-prs")
	w.waitStack("main <- issue-11: Issue 11", "issue-11 <- issue-12: Issue 12", "issue-12 <- issue-13: Issue 13")
	w.waitReport("stacked-prs", "an issue in my-org/web")

	// The PR at the bottom gets one more commit, which is in conflict with the PRs above.
	w.git("person", "fetch", "--quiet")
	w.git("person", "checkout", "--quiet", "issue-11")
	w.write("person/list", "start\n11 fixed\n")
	w.git("person", "commit", "--quiet", "-am", "Fix 11")
	w.git("person", "push", "--quiet")
	w.eventually(func() bool { return strings.Contains(w.git("fake/origin", "show", "issue-13:list"), "11 fixed") })
	w.waitStack("main <- issue-11: Issue 11, Fix 11", "issue-11 <- issue-12: Issue 12", "issue-12 <- issue-13: Issue 13")

	// Its squash merge closes the issue.
	w.git("person", "checkout", "--quiet", "main")
	w.git("person", "merge", "--quiet", "--squash", "origin/issue-11")
	w.git("person", "commit", "--quiet", "-m", "One (#21)")
	w.git("person", "push", "--quiet")
	prs, err := os.ReadFile(filepath.Join(w.fake, "prs.json"))
	require.NoError(t, err)
	var all []json.RawMessage
	require.NoError(t, json.Unmarshal(prs, &all))
	rest, err := json.Marshal(all[1:])
	require.NoError(t, err)
	w.write("fake/prs.json", string(rest))
	w.write("fake/issues.json", "["+strings.Join([]string{three, strings.Replace(two, "%s", "CLOSED", 1)}, ",")+"]")
	w.waitStack("main <- issue-12: Issue 12", "issue-12 <- issue-13: Issue 13")
	// Not "git worktree list": it fails when a worktree goes away at the same time.
	w.eventually(func() bool {
		left, err := os.ReadDir(filepath.Join(w.root, "checkout", ".git", "worktrees"))
		return len(left) == 0 && (err == nil || os.IsNotExist(err))
	}, "no worktree stays")
}
