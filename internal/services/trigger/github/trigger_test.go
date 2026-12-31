package github

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

const (
	prSettings    = `{"query":"org:o is:pr is:open","reviewer":"rev"}`
	issueSettings = `{"query":"org:o is:issue is:open","project":6}`
)

type object = map[string]any

func nodes(items ...any) object {
	return object{"totalCount": len(items), "nodes": lo.Ternary(items == nil, []any{}, items)}
}

func page(cursor string, items ...any) object {
	return object{"data": object{"search": object{
		"issueCount": len(items), "nodes": items, "pageInfo": object{"hasNextPage": cursor != "", "endCursor": cursor},
	}}}
}

// serve answers each request with the next page and records what was asked.
func serve(t *testing.T, status int, pages ...any) (*Trigger, *[]*http.Request, *[]string) {
	t.Helper()
	requests, bodies := &[]*http.Request{}, &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		index := min(len(*requests), len(pages)-1)
		*requests, *bodies = append(*requests, r), append(*bodies, string(body))
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(pages[index])
	}))
	t.Cleanup(server.Close)
	return New(slog.New(slog.DiscardHandler), Config{URL: server.URL}), requests, bodies
}

func trigger(settings string) model.Trigger {
	return model.Trigger{Name: "items", Settings: []byte(settings), Identity: model.Identity{Env: map[string]string{"GH_TOKEN": "t0ken-t0ken"}}}
}

func pollOne(t *testing.T, settings string, node object) object {
	t.Helper()
	src, _, _ := serve(t, http.StatusOK, page("", node))
	items, err := src.Poll(t.Context(), trigger(settings))
	require.NoError(t, err)
	require.Len(t, items, 1)
	return decode(t, items[0].Raw)
}

func decode(t *testing.T, raw []byte) object {
	t.Helper()
	var fields object
	require.NoError(t, json.Unmarshal(raw, &fields))
	return fields
}

func at(day int) string { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC).Format(time.RFC3339) }

func user(login string) any {
	if login == "" {
		return nil
	}
	if name, bot := strings.CutSuffix(login, "[bot]"); bot {
		return object{"__typename": "Bot", "login": name}
	}
	return object{"__typename": "User", "login": login}
}

func aCommit(oid string) object {
	return object{"commit": object{"oid": oid, "committedDate": at(1), "committedViaWeb": false, "committer": object{"email": "a@b.c"}, "parents": object{"totalCount": 1}}}
}

func updateBranch(oid string) object {
	return object{"commit": object{"oid": oid, "committedDate": at(1), "committedViaWeb": true, "committer": object{"email": "noreply@github.com"}, "parents": object{"totalCount": 2}}}
}

func mergeByHand(oid string) object {
	return object{"commit": object{"oid": oid, "committedDate": at(1), "committedViaWeb": false, "committer": object{"email": "a@b.c"}, "parents": object{"totalCount": 2}}}
}

func comment(id int, author string, day int, body string) object {
	return object{"databaseId": id, "author": user(author), "createdAt": at(day), "body": body}
}

func aReview(id int, author, state, oid string, day int, body string) object {
	return object{"databaseId": id, "author": user(author), "state": state, "submittedAt": at(day), "body": body, "commit": object{"oid": oid}}
}

func thread(resolved bool, last object) object {
	return object{"isResolved": resolved, "comments": nodes(last)}
}

// pr is a PR of "dev" with one commit "a"; changes replace its fields.
func aPR(changes object) object {
	node := object{
		"url": "https://github.com/o/r/pull/1", "number": 1, "title": "t", "repository": object{"name": "r"}, "author": user("dev"),
		"headRefOid": "a", "baseRefName": "main", "mergeable": "MERGEABLE", "labels": nodes(object{"name": "ready"}),
		"commits": nodes(aCommit("a")), "reviews": nodes(), "reviewThreads": nodes(), "comments": nodes(),
		"head": object{"nodes": []any{object{"commit": object{"committedDate": at(1), "statusCheckRollup": object{"state": "SUCCESS"}}}}},
	}
	for name, value := range changes {
		node[name] = value
	}
	return node
}

func TestPR(t *testing.T) {
	got := pollOne(t, prSettings, aPR(nil))
	assert.Equal(t, object{
		"url": "https://github.com/o/r/pull/1", "number": 1.0, "title": "t", "repo": "r", "author": "dev", "labels": []any{"ready"},
		"head_sha": "a", "base": "main", "mergeable": "MERGEABLE", "ci": "SUCCESS",
		"needs_review": true, "approved": false, "changes_requested": false,
		"unanswered": 0.0, "last_comment_id": 0.0, "last_reply_at": "", "last_person_review_at": "", "truncated": false,
	}, got)
	assert.Empty(t, pollOne(t, prSettings, aPR(object{"author": nil}))["author"])
}

func TestReviewState(t *testing.T) {
	approved, refused := aReview(1, "rev", "APPROVED", "a", 2, "nice"), aReview(1, "rev", "CHANGES_REQUESTED", "a", 2, "no")
	for name, test := range map[string]struct {
		change                       object
		needsReview, approved, block bool
	}{
		"no review":                     {object{}, true, false, false},
		"somebody else approved":        {object{"reviews": nodes(aReview(1, "other", "APPROVED", "a", 2, ""))}, true, false, false},
		"approved":                      {object{"reviews": nodes(approved)}, false, true, false},
		"changes requested":             {object{"reviews": nodes(refused)}, false, false, true},
		"approval was dismissed":        {object{"reviews": nodes(aReview(1, "rev", "DISMISSED", "a", 2, ""))}, true, false, false},
		"only commented":                {object{"reviews": nodes(aReview(1, "rev", "COMMENTED", "a", 2, "?"))}, true, false, false},
		"approved, then commented":      {object{"reviews": nodes(approved, aReview(2, "rev", "COMMENTED", "a", 3, ""))}, false, true, false},
		"refused, then approved":        {object{"reviews": nodes(refused, aReview(2, "rev", "APPROVED", "a", 3, ""))}, false, true, false},
		"Update branch":                 {object{"reviews": nodes(approved), "commits": nodes(aCommit("a"), updateBranch("b"))}, false, true, false},
		"Update branch, then a commit":  {object{"reviews": nodes(approved), "commits": nodes(aCommit("a"), updateBranch("b"), aCommit("c"))}, true, false, false},
		"merge by hand":                 {object{"reviews": nodes(approved), "commits": nodes(aCommit("a"), mergeByHand("b"))}, true, false, false},
		"rebased":                       {object{"reviews": nodes(approved), "commits": nodes(aCommit("a2"))}, true, false, false},
		"reviewed commit is gone":       {object{"reviews": nodes(object{"databaseId": 1, "author": user("rev"), "state": "APPROVED", "submittedAt": at(2), "body": "", "commit": nil})}, true, false, false},
		"finding answered, no commit":   {object{"reviews": nodes(refused), "comments": nodes(comment(5, "dev", 3, "not a bug"))}, true, false, true},
		"approved, author says thanks":  {object{"reviews": nodes(approved), "comments": nodes(comment(5, "dev", 3, "thanks"))}, false, true, false},
		"finding, author asks a person": {object{"reviews": nodes(refused), "comments": nodes(comment(5, "dev", 3, "<!-- question -->\nwhich?"))}, false, false, true},
		"another person refuses":        {object{"reviews": nodes(approved, aReview(2, "other", "CHANGES_REQUESTED", "a", 3, "wait"))}, false, false, true},
		"that person approves later":    {object{"reviews": nodes(aReview(2, "other", "CHANGES_REQUESTED", "a", 1, "wait"), approved, aReview(3, "other", "APPROVED", "a", 4, ""))}, false, true, false},
		"too many comments to be sure":  {object{"reviews": nodes(approved), "comments": object{"totalCount": 101, "nodes": []any{}}}, false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := pollOne(t, prSettings, aPR(test.change))
			assert.Equal(t, test.needsReview, got["needs_review"], "needs_review")
			assert.Equal(t, test.approved, got["approved"], "approved")
			assert.Equal(t, test.block, got["changes_requested"], "changes_requested")
		})
	}
}

// mayPush is a review of somebody who can push to the repo.
func mayPush(review object) object {
	review["authorCanPushToRepository"] = true
	return review
}

func TestWithoutReviewerOnlyThoseWhoMayPushCount(t *testing.T) {
	member, stranger := mayPush(aReview(1, "member", "APPROVED", "a", 2, "")), aReview(2, "stranger", "APPROVED", "a", 3, "")
	for name, test := range map[string]struct {
		reviews                      []any
		needsReview, approved, block bool
	}{
		"a member approves":                          {[]any{member}, false, true, false},
		"a stranger approves":                        {[]any{stranger}, true, false, false},
		"a stranger refuses":                         {[]any{aReview(2, "stranger", "CHANGES_REQUESTED", "a", 3, "no")}, true, false, true},
		"a member refuses, then a stranger approves": {[]any{mayPush(aReview(1, "member", "CHANGES_REQUESTED", "a", 2, "no")), stranger}, false, false, true},
		"the author only comments":                   {[]any{mayPush(aReview(1, "dev", "COMMENTED", "a", 2, ""))}, true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := pollOne(t, `{"query":"repo:o/r is:pr"}`, aPR(object{"reviews": nodes(test.reviews...)}))
			assert.Equal(t, test.needsReview, got["needs_review"], "needs_review")
			assert.Equal(t, test.approved, got["approved"], "approved")
			assert.Equal(t, test.block, got["changes_requested"], "changes_requested")
		})
	}
}

func TestAsksWhoMayPush(t *testing.T) {
	src, _, bodies := serve(t, http.StatusOK, page("", aPR(nil)))
	_, err := src.Poll(t.Context(), trigger(prSettings))
	require.NoError(t, err)
	assert.Contains(t, (*bodies)[0], "authorCanPushToRepository")
}

func TestUnanswered(t *testing.T) {
	question := comment(1, "anyone", 2, "why?")
	for name, test := range map[string]struct {
		change object
		want   int
		last   int
	}{
		"nothing":                           {object{}, 0, 0},
		"comment":                           {object{"comments": nodes(question)}, 1, 1},
		"comment of a deleted account":      {object{"comments": nodes(comment(1, "", 2, "why?"))}, 1, 1},
		"comment of a bot":                  {object{"comments": nodes(comment(1, "codecov[bot]", 2, "80%"))}, 0, 0},
		"the reviewer is a bot":             {object{"comments": nodes(comment(1, "rev[bot]", 2, "why?"))}, 1, 1},
		"plain answer":                      {object{"comments": nodes(question, comment(2, "dev", 3, "because"))}, 0, 0},
		"comment after the answer":          {object{"comments": nodes(comment(2, "dev", 1, "hello"), question)}, 1, 1},
		"answer that names it":              {object{"comments": nodes(question, comment(2, "dev", 3, "<!-- reply 1 -->\nbecause"))}, 0, 0},
		"answer with a prefix":              {object{"comments": nodes(question, comment(2, "dev", 3, "<!-- my-tool:reply 1 -->\nbecause"))}, 0, 0},
		"second one came meanwhile":         {object{"comments": nodes(question, comment(3, "anyone", 3, "and this?"), comment(2, "dev", 4, "<!-- reply 1 -->\nbecause"))}, 1, 3},
		"a question to a person":            {object{"comments": nodes(question, comment(2, "dev", 3, "<!-- needs-owner -->\nwhich?"))}, 1, 1},
		"somebody else names it":            {object{"comments": nodes(question, comment(2, "other", 3, "x <!-- reply 1 -->"))}, 2, 2},
		"status of somebody else":           {object{"comments": nodes(comment(2, "other", 3, "<!-- status -->\nx"))}, 0, 0},
		"reviewer asks a person":            {object{"reviews": nodes(aReview(7, "rev", "COMMENTED", "a", 2, "<!-- needs-owner -->\nwhich?"))}, 0, 0},
		"refusal with a marker":             {object{"reviews": nodes(aReview(7, "rev", "CHANGES_REQUESTED", "a", 2, "<!-- x -->\nno"))}, 1, 7},
		"thread":                            {object{"reviewThreads": nodes(thread(false, question))}, 1, 1},
		"thread answered":                   {object{"reviewThreads": nodes(thread(false, comment(2, "dev", 3, "done")))}, 0, 0},
		"thread resolved":                   {object{"reviewThreads": nodes(thread(true, question))}, 0, 0},
		"plain comment is not for a thread": {object{"reviewThreads": nodes(thread(false, question)), "comments": nodes(comment(2, "dev", 3, "x"))}, 1, 1},
		"changes requested with a text":     {object{"reviews": nodes(aReview(7, "rev", "CHANGES_REQUESTED", "a", 2, "please"))}, 1, 7},
		"review without a text":             {object{"reviews": nodes(aReview(7, "rev", "COMMENTED", "a", 2, ""))}, 0, 0},
		"approval with a text":              {object{"reviews": nodes(aReview(7, "rev", "APPROVED", "a", 2, "nice"))}, 0, 0},
		"review of the author":              {object{"reviews": nodes(aReview(7, "dev", "COMMENTED", "a", 2, "a reply"))}, 0, 0},
		"the newest one":                    {object{"comments": nodes(comment(9, "anyone", 2, "x")), "reviewThreads": nodes(thread(false, comment(5, "anyone", 7, "y")), thread(false, comment(6, "anyone", 6, "z")))}, 3, 5},
	} {
		t.Run(name, func(t *testing.T) {
			got := pollOne(t, prSettings, aPR(test.change))
			assert.EqualValues(t, test.want, got["unanswered"])
			assert.EqualValues(t, test.last, got["last_comment_id"])
		})
	}
}

func TestLastReply(t *testing.T) {
	got := pollOne(t, prSettings, aPR(object{
		"comments":      nodes(comment(1, "dev", 2, "x"), comment(2, "dev", 9, "<!-- needs-owner -->"), comment(3, "other", 8, "x")),
		"reviewThreads": nodes(thread(true, comment(4, "dev", 4, "done"))),
	}))
	assert.Equal(t, at(4), got["last_reply_at"])
}

func TestLastPersonReview(t *testing.T) {
	reviews := []any{
		mayPush(aReview(1, "ann", "COMMENTED", "a", 2, "x")), mayPush(aReview(2, "bob", "APPROVED", "a", 3, "")),
		mayPush(aReview(3, "rev", "APPROVED", "a", 4, "")), mayPush(aReview(4, "dev", "COMMENTED", "a", 5, "")),
		mayPush(aReview(5, "ci[bot]", "COMMENTED", "a", 6, "x")), aReview(6, "stranger", "APPROVED", "a", 7, ""),
	}
	assert.Equal(t, at(3), pollOne(t, prSettings, aPR(object{"reviews": nodes(reviews...)}))["last_person_review_at"])
}

func TestCI(t *testing.T) {
	head := func(date string, rollup any) object {
		return aPR(object{"head": object{"nodes": []any{object{"commit": object{"committedDate": date, "statusCheckRollup": rollup}}}}})
	}
	for state, want := range map[string]string{
		"SUCCESS": "SUCCESS", "FAILURE": "FAILURE", "ERROR": "FAILURE", "PENDING": "PENDING", "EXPECTED": "PENDING", "NEW": "PENDING",
	} {
		assert.Equal(t, want, pollOne(t, prSettings, head(at(1), object{"state": state}))["ci"], state)
	}
	assert.Equal(t, "NONE", pollOne(t, prSettings, head(at(1), nil))["ci"])
	assert.Equal(t, "PENDING", pollOne(t, prSettings, head(time.Now().UTC().Format(time.RFC3339), nil))["ci"], "checks appear some seconds after a push")
}

func anIssue(changes object) object {
	node := object{
		"url": "https://github.com/o/r/issues/1", "number": 1, "title": "t", "repository": object{"name": "r"}, "author": user("dev"),
		"labels": nodes(object{"name": "ready"}), "assignees": nodes(object{"login": "dev"}), "projectItems": nodes(), "parent": nil,
		"subIssuesSummary": object{"total": 3, "completed": 2}, "blockedBy": nodes(), "closedByPullRequestsReferences": nodes(),
	}
	for name, value := range changes {
		node[name] = value
	}
	return node
}

func onBoard(number int, status string) object {
	return object{"project": object{"number": number}, "fieldValueByName": lo.Ternary[any](status == "", nil, object{"name": status})}
}

func TestIssue(t *testing.T) {
	assert.Equal(t, object{
		"url": "https://github.com/o/r/issues/1", "number": 1.0, "title": "t", "repo": "r", "author": "dev", "labels": []any{"ready"},
		"assignees": []any{"dev"}, "status": "", "parent": "", "parent_status": "", "parent_assignees": []any{}, "sub_issues": 3.0, "open_sub_issues": 1.0,
		"blocked_by": []any{}, "open_before": []any{}, "pr": "none",
	}, pollOne(t, issueSettings, anIssue(nil)))
}

func TestIssueStatus(t *testing.T) {
	parent := object{"url": "https://github.com/o/r/issues/9", "projectItems": nodes(onBoard(6, "In Progress"))}
	got := pollOne(t, issueSettings, anIssue(object{"projectItems": nodes(onBoard(2, "Done"), onBoard(6, "Todo")), "parent": parent}))
	assert.Equal(t, "Todo", got["status"])
	assert.Equal(t, "In Progress", got["parent_status"])
	assert.Equal(t, "https://github.com/o/r/issues/9", got["parent"])

	assert.Empty(t, pollOne(t, issueSettings, anIssue(object{"projectItems": nodes(onBoard(6, ""))}))["status"])
	assert.Empty(t, pollOne(t, `{"query":"org:o is:issue"}`, anIssue(object{"projectItems": nodes(onBoard(6, "Todo"))}))["status"], "no project in the settings")
}

// The board needs a token with one more scope, so nobody without a board may be asked for it.
func TestBoardIsAskedOnlyWithAProject(t *testing.T) {
	for settings, want := range map[string]bool{issueSettings: true, `{"query":"org:o is:issue"}`: false} {
		src, _, bodies := serve(t, http.StatusOK, page("", anIssue(nil)))
		_, err := src.Poll(t.Context(), trigger(settings))
		require.NoError(t, err)
		assert.Equal(t, want, strings.Contains((*bodies)[0], "projectItems"), settings)
		assert.Equal(t, want, strings.Contains((*bodies)[0], "...board"), settings)
	}
}

func TestIssueBlockedBy(t *testing.T) {
	got := pollOne(t, issueSettings, anIssue(object{"blockedBy": nodes(object{"url": "u2", "state": "OPEN"}, object{"url": "u3", "state": "CLOSED"})}))
	assert.Equal(t, []any{"u2"}, got["blocked_by"])
}

func TestIssueOfAnEpic(t *testing.T) {
	sibling := func(number, state string) object {
		return object{"url": "https://github.com/o/r/issues/" + number, "state": state}
	}
	epic := object{
		"url": "https://github.com/o/plan/issues/9", "assignees": nodes(object{"login": "bot"}),
		// The null is an issue in a repo that the token cannot read.
		"subIssues": nodes(sibling("7", "CLOSED"), sibling("5", "OPEN"), nil, sibling("1", "OPEN"), sibling("2", "OPEN")),
	}
	got := pollOne(t, issueSettings, anIssue(object{"parent": epic}))
	assert.Equal(t, []any{"bot"}, got["parent_assignees"])
	assert.Equal(t, []any{"https://github.com/o/r/issues/5"}, got["open_before"], "neither closed ones nor those that come later")
}

func TestIssuePR(t *testing.T) {
	state := func(state string, draft bool) object { return object{"state": state, "isDraft": draft} }
	draft, open, merged, closed := state("OPEN", true), state("OPEN", false), state("MERGED", false), state("CLOSED", false)
	for want, all := range map[string][][]any{
		"none": {{}}, "draft": {{draft}, {merged, draft}}, "open": {{open}, {closed, open}, {draft, open}}, "merged": {{merged, closed}}, "closed": {{closed}},
	} {
		for _, prs := range all {
			assert.Equal(t, want, pollOne(t, issueSettings, anIssue(object{"closedByPullRequestsReferences": nodes(prs...)}))["pr"], prs)
		}
	}
}

func TestPollReadsAllPages(t *testing.T) {
	src, requests, bodies := serve(t, http.StatusOK, page("next", aPR(nil)), page("", aPR(object{"url": "https://github.com/o/r/pull/2"})))
	items, err := src.Poll(t.Context(), trigger(prSettings))
	require.NoError(t, err)
	assert.Equal(t, []string{"https://github.com/o/r/pull/1", "https://github.com/o/r/pull/2"}, lo.Map(items, func(item model.Item, _ int) string { return item.ID }))

	require.Len(t, *requests, 2)
	assert.Equal(t, "Bearer t0ken-t0ken", (*requests)[0].Header.Get("Authorization"))
	assert.Contains(t, (*bodies)[0], "org:o is:pr is:open")
	assert.Contains(t, (*bodies)[1], `"after":"next"`)
}

func TestPollUsesID(t *testing.T) {
	src, _, _ := serve(t, http.StatusOK, page("", aPR(nil)))
	asked := trigger(prSettings)
	asked.ID = mock.Template(func(model.Item, string) (string, error) { return "mine", nil })
	items, err := src.Poll(t.Context(), asked)
	require.NoError(t, err)
	assert.Equal(t, "mine", items[0].ID)
}

func TestPollFails(t *testing.T) {
	many := page("", aPR(nil))
	many["data"].(object)["search"].(object)["issueCount"] = 1001
	partial := page("", aPR(nil))
	partial["errors"] = []any{object{"message": "Something went wrong"}}
	for name, test := range map[string]struct {
		status int
		answer any
		want   string
	}{
		"wrong token":       {http.StatusUnauthorized, object{"message": "Bad credentials"}, "Bad credentials"},
		"errors and data":   {http.StatusOK, partial, "Something went wrong"},
		"not JSON objects":  {http.StatusOK, "x", "read the answer"},
		"empty answer":      {http.StatusOK, object{}, "no data"},
		"too many to print": {http.StatusOK, many, "1000"},
	} {
		t.Run(name, func(t *testing.T) {
			src, _, _ := serve(t, test.status, test.answer)
			items, err := src.Poll(t.Context(), trigger(prSettings))
			require.ErrorContains(t, err, test.want)
			assert.ErrorContains(t, err, "trigger items")
			assert.Nil(t, items)
		})
	}
}

func TestPollNeedsAToken(t *testing.T) {
	src, requests, _ := serve(t, http.StatusOK, page(""))
	asked := trigger(prSettings)
	asked.Identity.Env = nil
	_, err := src.Poll(t.Context(), asked)
	require.ErrorContains(t, err, "GH_TOKEN")
	assert.Empty(t, *requests)
}

func TestCheck(t *testing.T) {
	src := New(slog.New(slog.DiscardHandler), Config{})
	for _, good := range []string{prSettings, issueSettings, `{"query":"repo:o/r type:pr"}`, `{"query":"is:issue user:me -label:x"}`} {
		assert.NoError(t, src.Check([]byte(good)), good)
	}
	for settings, want := range map[string]string{
		`{}`:                                         "query",
		`{"query":"org:o is:open"}`:                  "is:issue or is:pr",
		`{"query":"org:o is:pr is:issue"}`:           "is:issue or is:pr",
		`{"query":"is:pr is:open"}`:                  "org:, repo: or user:",
		`{"query":"is:pr -org:o"}`:                   "org:, repo: or user:",
		`{"query":"org:o is:pr","reviwer":"x"}`:      "reviwer",
		`{"query":"org:o is:pr","project":6}`:        "project",
		`{"query":"org:o is:issue","reviewer":"x"}`:  "reviewer",
		`{"query":"org:o is:issue","project":"six"}`: "project",
	} {
		assert.ErrorContains(t, src.Check([]byte(settings)), want, settings)
	}
}

func TestItemsHaveShortNames(t *testing.T) {
	src, _, _ := serve(t, http.StatusOK, page("", aPR(nil)))
	items, err := src.Poll(t.Context(), trigger(prSettings))
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "https://github.com/o/r/pull/1", items[0].ID)
	assert.Equal(t, "r#1", items[0].Name)
	assert.Contains(t, []string{"pr", "issue"}, items[0].Type)
}

func TestItemsKnowTheirParent(t *testing.T) {
	closes := func(number int, state string) object {
		return object{"url": fmt.Sprintf("https://github.com/o/r/issues/%d", number), "state": state}
	}
	above := object{"url": "https://github.com/o/plan/issues/9", "projectItems": nodes()}
	for name, test := range map[string]struct {
		settings string
		node     object
		want     string
	}{
		"a sub-issue":                  {issueSettings, anIssue(object{"parent": above}), "https://github.com/o/plan/issues/9"},
		"an issue alone":               {issueSettings, anIssue(nil), ""},
		"a PR that closes an issue":    {prSettings, aPR(object{"closingIssuesReferences": nodes(closes(5, "OPEN"))}), "https://github.com/o/r/issues/5"},
		"a PR with a closed issue":     {prSettings, aPR(object{"closingIssuesReferences": nodes(closes(5, "CLOSED"), closes(6, "OPEN"))}), "https://github.com/o/r/issues/6"},
		"a PR with only closed ones":   {prSettings, aPR(object{"closingIssuesReferences": nodes(closes(5, "CLOSED"))}), ""},
		"a PR that closes no issue":    {prSettings, aPR(nil), ""},
		"a PR whose issues are hidden": {prSettings, aPR(object{"closingIssuesReferences": nil}), ""},
	} {
		t.Run(name, func(t *testing.T) {
			src, _, bodies := serve(t, http.StatusOK, page("", test.node))
			items, err := src.Poll(t.Context(), trigger(test.settings))
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, test.want, items[0].Parent)
			assert.Equal(t, test.settings == prSettings, strings.Contains((*bodies)[0], "closingIssuesReferences"))
		})
	}
}
