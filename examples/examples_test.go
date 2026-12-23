// Package examples checks the example configurations and their jq files.
package examples

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itchyny/gojq"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/services/config/hcl"
)

func TestExamplesLoad(t *testing.T) {
	files, err := filepath.Glob("*/fabrk.hcl")
	require.NoError(t, err)
	require.Len(t, files, 2)
	for _, file := range files {
		loader := hcl.New(slog.New(slog.DiscardHandler), hcl.Config{Environ: []string{"HOME=/home/me", "FABRK_VAR_writer_token=w", "FABRK_VAR_reviewer_token=r"}})
		cfg, err := loader.Load(t.Context(), filepath.Dir(file))
		require.NoError(t, err)
		assert.NotEmpty(t, cfg.Rules)
	}
}

// ask puts one search result through a jq file, as gh does.
func ask(t *testing.T, file, node string) map[string]any {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("github-flow", file))
	require.NoError(t, err)
	query, err := gojq.Parse(string(text))
	require.NoError(t, err)
	code, err := gojq.Compile(query, gojq.WithEnvironLoader(func() []string { return []string{"WRITER=writer", "REVIEWER=reviewer"} }))
	require.NoError(t, err)
	var answer any
	require.NoError(t, json.Unmarshal([]byte(`{"data":{"search":{"nodes":[`+node+`]}}}`), &answer), node)
	results := code.Run(answer)
	value, ok := results.Next()
	require.True(t, ok)
	if err, failed := value.(error); failed {
		require.NoError(t, err)
	}
	_, more := results.Next()
	assert.False(t, more, "one item per node")
	return value.(map[string]any)
}

type pr struct {
	commits, reviews, threads, comments []string
	ci                                  string // JSON of statusCheckRollup
}

func (p pr) json() string {
	last := len(p.commits) - 1
	commits := lo.Map(p.commits, func(commit string, index int) string {
		return strings.Replace(commit, "CI", lo.Ternary(index == last && p.ci != "", p.ci, "null"), 1)
	})
	list := func(items []string) string { return `{"nodes":[` + strings.Join(items, ",") + `]}` }
	return `{"url":"https://github.com/o/r/pull/1","title":"t","headRefOid":"head","commits":` + list(commits) + `,"reviews":` + list(p.reviews) +
		`,"reviewThreads":` + list(p.threads) + `,"comments":` + list(p.comments) + `}`
}

func commit(oid string) string {
	return `{"commit":{"oid":"` + oid + `","committedViaWeb":false,"parents":{"totalCount":1},"committer":{"email":"a@b.c"},"statusCheckRollup":CI}}`
}

func updateBranch(oid string) string {
	return `{"commit":{"oid":"` + oid + `","committedViaWeb":true,"parents":{"totalCount":2},"committer":{"email":"noreply@github.com"},"statusCheckRollup":CI}}`
}

func mergeByHand(oid string) string {
	return `{"commit":{"oid":"` + oid + `","committedViaWeb":false,"parents":{"totalCount":2},"committer":{"email":"a@b.c"},"statusCheckRollup":CI}}`
}

func review(author, state, oid, body, at string) string {
	return `{"id":"R` + at + `","author":{"login":"` + author + `"},"state":"` + state + `","body":"` + body + `","submittedAt":"` + at + `","commit":{"oid":"` + oid + `"}}`
}

func thread(resolved, lastAuthor, at string) string {
	return `{"isResolved":` + resolved + `,"comments":{"nodes":[{"id":"T` + at + `","author":{"login":"` + lastAuthor + `"},"createdAt":"` + at + `"}]}}`
}

func comment(author, at string) string {
	return `{"id":"C` + at + `","author":{"login":"` + author + `"},"createdAt":"` + at + `"}`
}

func TestUnreviewedCommits(t *testing.T) {
	reviewed := []string{review("reviewer", "APPROVED", "a", "", "1")}
	for name, test := range map[string]struct {
		pr   pr
		want int
	}{
		"no review":                    {pr{commits: []string{commit("a")}}, 1},
		"somebody else's review":       {pr{commits: []string{commit("a")}, reviews: []string{review("other", "APPROVED", "a", "", "1")}}, 1},
		"reviewed":                     {pr{commits: []string{commit("a")}, reviews: reviewed}, 0},
		"Update branch":                {pr{commits: []string{commit("a"), updateBranch("b")}, reviews: reviewed}, 0},
		"Update branch, then a commit": {pr{commits: []string{commit("a"), updateBranch("b"), commit("c")}, reviews: reviewed}, 1},
		"merge by hand":                {pr{commits: []string{commit("a"), mergeByHand("b")}, reviews: reviewed}, 1},
		"rebased":                      {pr{commits: []string{commit("a2")}, reviews: reviewed}, 1},
	} {
		assert.EqualValues(t, test.want, ask(t, "prs.jq", test.pr.json())["unreviewed_commits"], name)
	}
}

func TestWaitingComments(t *testing.T) {
	for name, test := range map[string]struct {
		pr   pr
		want int
		last string
	}{
		"nothing":                       {pr{}, 0, ""},
		"thread answered by the writer": {pr{threads: []string{thread("false", "writer", "1")}}, 0, ""},
		"thread waits":                  {pr{threads: []string{thread("false", "anyone", "1")}}, 1, "T1"},
		"thread resolved":               {pr{threads: []string{thread("true", "anyone", "1")}}, 0, ""},
		"comment waits":                 {pr{comments: []string{comment("writer", "1"), comment("anyone", "2")}}, 1, "C2"},
		"comment answered":              {pr{comments: []string{comment("anyone", "1"), comment("writer", "2")}}, 0, ""},
		"changes requested, only body":  {pr{reviews: []string{review("reviewer", "CHANGES_REQUESTED", "a", "please", "3")}}, 1, "R3"},
		"that review answered":          {pr{reviews: []string{review("reviewer", "CHANGES_REQUESTED", "a", "please", "3")}, comments: []string{comment("writer", "4")}}, 0, ""},
		"approval with a body":          {pr{reviews: []string{review("reviewer", "APPROVED", "a", "nice", "3")}}, 0, ""},
		"review of the writer":          {pr{reviews: []string{review("writer", "COMMENTED", "a", "a reply", "3")}}, 0, ""},
		"the newest one is the key":     {pr{comments: []string{comment("anyone", "5")}, threads: []string{thread("false", "anyone", "7"), thread("false", "anyone", "6")}}, 3, "T7"},
	} {
		test.pr.commits = []string{commit("a")}
		got := ask(t, "prs.jq", test.pr.json())
		assert.EqualValues(t, test.want, got["waiting_comments"], name)
		assert.Equal(t, test.last, got["last_comment_id"], name)
	}
}

func TestDeletedAuthor(t *testing.T) {
	node := pr{commits: []string{commit("a")}, comments: []string{`{"id":"C1","author":null,"createdAt":"1"}`}}.json()
	assert.EqualValues(t, 1, ask(t, "prs.jq", node)["waiting_comments"])
}

func TestCI(t *testing.T) {
	for state, want := range map[string]string{
		"null": "NONE", `{"state":"SUCCESS"}`: "SUCCESS", `{"state":"FAILURE"}`: "FAILURE", `{"state":"ERROR"}`: "FAILURE",
		`{"state":"PENDING"}`: "PENDING", `{"state":"EXPECTED"}`: "PENDING",
	} {
		assert.Equal(t, want, ask(t, "prs.jq", pr{commits: []string{commit("a")}, ci: state}.json())["ci"], state)
	}
}

func TestIssuesJq(t *testing.T) {
	const draft, open, merged, closed = `{"state":"OPEN","isDraft":true}`, `{"state":"OPEN","isDraft":false}`, `{"state":"MERGED","isDraft":false}`, `{"state":"CLOSED","isDraft":false}`
	for _, test := range []struct {
		want string
		prs  []string
	}{{"none", nil}, {"draft", []string{draft}}, {"open", []string{open}}, {"merged", []string{merged}}, {"closed", []string{closed}}, {"open", []string{closed, open}}, {"merged", []string{merged, closed}}} {
		got := ask(t, "issues.jq", `{"url":"https://github.com/o/r/issues/1","title":"t","labels":{"nodes":[{"name":"ready"}]},
			"blockedBy":{"nodes":[{"url":"https://github.com/o/r/issues/2","state":"OPEN"},{"url":"https://github.com/o/r/issues/3","state":"CLOSED"}]},
			"closedByPullRequestsReferences":{"nodes":[`+strings.Join(test.prs, ",")+`]}}`)
		assert.Equal(t, test.want, got["pr"], test.prs)
		assert.Equal(t, []any{"ready"}, got["labels"])
		assert.Equal(t, []any{"https://github.com/o/r/issues/2"}, got["blocked_by"], "a closed blocker does not block")
	}
}
