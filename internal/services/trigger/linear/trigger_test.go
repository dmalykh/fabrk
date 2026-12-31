package linear

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

const (
	issueSettings   = `{"issues":{"labels":{"name":{"eq":"ready"}}}}`
	projectSettings = `{"projects":{"labels":{"name":{"eq":"ready"}}}}`
	baseURL         = "https://linear.app/acme/issue/"
)

type object = map[string]any

func nodes(items ...any) object {
	return object{"pageInfo": object{"hasNextPage": false}, "nodes": lo.Ternary(items == nil, []any{}, items)}
}

func page(cursor string, items ...any) object {
	return object{"data": object{"found": object{"nodes": items, "pageInfo": object{"hasNextPage": cursor != "", "endCursor": cursor}}}}
}

type request struct{ authorization, body string }

// serve answers each request with the next page and records what was asked.
func serve(t *testing.T, status int, pages ...any) (*Trigger, *[]request) {
	t.Helper()
	requests := &[]request{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		index := min(len(*requests), len(pages)-1)
		*requests = append(*requests, request{r.Header.Get("Authorization"), string(body)})
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(pages[index])
	}))
	t.Cleanup(server.Close)
	return New(slog.New(slog.DiscardHandler), Config{URL: server.URL}), requests
}

func trigger(settings string) model.Trigger {
	return model.Trigger{Name: "items", Settings: []byte(settings), Identity: model.Identity{Name: "me", Env: map[string]string{"LINEAR_API_KEY": "k3y-k3y"}}}
}

func pollOne(t *testing.T, settings string, node object) (model.Item, object) {
	t.Helper()
	src, _ := serve(t, http.StatusOK, page("", node))
	items, err := src.Poll(t.Context(), trigger(settings))
	require.NoError(t, err)
	require.Len(t, items, 1)
	var fields object
	require.NoError(t, json.Unmarshal(items[0].Raw, &fields))
	return items[0], fields
}

func status(name, kind string) object { return object{"name": name, "type": kind} }

func relation(kind, key, stateType string, trashed any) object {
	return object{"type": kind, "issue": object{"url": baseURL + key + "/some-title", "trashed": trashed, "state": object{"type": stateType}}}
}

// anIssue has nothing that is optional; changes replace its fields.
func anIssue(changes object) object {
	return lo.Assign(object{
		"url": baseURL + "ABC-1/export-as-csv", "identifier": "ABC-1", "title": "Export as CSV", "priority": 2, "branchName": "ann/abc-1",
		"team": object{"key": "ABC"}, "project": nil, "creator": nil, "assignee": nil, "labels": nodes(), "state": status("Todo", "unstarted"),
		"parent": nil, "children": nodes(), "openChildren": nodes(), "inverseRelations": nodes(),
	}, changes)
}

func aProject(changes object) object {
	return lo.Assign(object{
		"id": "p1", "url": "https://linear.app/acme/project/export-0a1b", "name": "Export", "priority": 1, "status": status("In Progress", "started"),
		"lead": object{"displayName": "ann"}, "labels": nodes(object{"name": "ready"}), "issues": nodes(object{"trashed": nil}, object{"trashed": nil}),
	}, changes)
}

func TestIssue(t *testing.T) {
	item, got := pollOne(t, issueSettings, anIssue(nil))
	assert.Equal(t, object{
		"url": baseURL + "ABC-1", "identifier": "ABC-1", "title": "Export as CSV", "team": "ABC", "project": "", "project_id": "",
		"author": "", "assignee": "", "labels": []any{}, "priority": 2.0, "branch": "ann/abc-1", "status": "Todo", "status_type": "unstarted",
		"parent": "", "parent_status": "", "parent_status_type": "", "sub_issues": 0.0, "open_sub_issues": 0.0, "blocked_by": []any{},
		"open_before": []any{},
	}, got)
	assert.Equal(t, baseURL+"ABC-1", item.ID, "the title is not a part of the id, because it can change")
	assert.Equal(t, "ABC-1", item.Name)
	assert.Equal(t, "issue", item.Type)
	assert.Empty(t, item.Parent)
	assert.Equal(t, baseURL+"ABC-1", item.Link())
}

func TestIssueWithEverything(t *testing.T) {
	inProject := object{"project": object{"id": "p1", "name": "Export"}}
	item, _ := pollOne(t, issueSettings, anIssue(inProject))
	assert.Equal(t, "p1", item.Parent, "without a parent issue it belongs to the project")

	item, got := pollOne(t, issueSettings, anIssue(lo.Assign(inProject, object{
		"creator": object{"displayName": "ann"}, "assignee": object{"displayName": "bob"}, "labels": nodes(object{"name": "ready"}, object{"name": "api"}),
		"parent":       object{"url": baseURL + "ABC-9/all-exports", "state": status("Doing", "started")},
		"children":     nodes(object{"trashed": nil}, object{"trashed": true}, object{"trashed": nil}),
		"openChildren": nodes(object{"trashed": nil}),
	})))
	assert.Equal(t, baseURL+"ABC-9", item.Parent)
	for field, want := range (object{
		"project": "Export", "project_id": "p1", "author": "ann", "assignee": "bob", "labels": []any{"ready", "api"},
		"parent": baseURL + "ABC-9", "parent_status": "Doing", "parent_status_type": "started", "sub_issues": 2.0, "open_sub_issues": 1.0,
	}) {
		assert.Equal(t, want, got[field], field)
	}
}

func TestBlockedBy(t *testing.T) {
	_, got := pollOne(t, issueSettings, anIssue(object{"inverseRelations": nodes(
		relation("blocks", "ABC-2", "started", nil),
		relation("blocks", "ABC-3", "completed", nil),
		relation("blocks", "ABC-4", "canceled", nil),
		relation("blocks", "ABC-5", "duplicate", nil),
		relation("blocks", "ABC-6", "backlog", true),
		relation("related", "ABC-7", "started", nil),
		relation("blocks", "XYZ-8", "triage", nil),
	)}))
	assert.Equal(t, []any{baseURL + "ABC-2", baseURL + "XYZ-8"}, got["blocked_by"])
}

func TestOpenBefore(t *testing.T) {
	inProject := func(key string, order float64, changes object) object {
		return anIssue(lo.Assign(object{"url": baseURL + key + "/title", "identifier": key, "project": object{"id": "p1", "name": "Export"}, "sortOrder": order}, changes))
	}
	milestone := func(order float64) object { return object{"projectMilestone": object{"sortOrder": order}} }
	under := func(parent string, order float64) object {
		return object{"parent": object{"url": baseURL + parent + "/title", "state": status("Todo", "unstarted")}, "subIssueSortOrder": order}
	}
	src, _ := serve(t, http.StatusOK,
		page("next",
			inProject("NO-MILESTONE", -50, nil),
			inProject("SECOND", 1, milestone(2)),
			inProject("CHILD-2", -99, under("SECOND", 8)),
			inProject("CHILD-1", 99, under("SECOND", 7)),
			anIssue(object{"url": baseURL + "ALONE/title", "sortOrder": 99}),
		),
		page("",
			inProject("DONE", -9, lo.Assign(milestone(1), object{"state": status("Done", "completed")})),
			inProject("FIRST", 5, milestone(1)),
			inProject("OTHER", 99, object{"project": object{"id": "p2", "name": "Import"}}),
		))
	items, err := src.Poll(t.Context(), trigger(issueSettings))
	require.NoError(t, err)
	got := map[string][]string{}
	for _, item := range items {
		var fields struct {
			OpenBefore []string `json:"open_before"`
		}
		require.NoError(t, json.Unmarshal(item.Raw, &fields))
		got[strings.TrimPrefix(item.ID, baseURL)] = lo.Map(fields.OpenBefore, func(url string, _ int) string { return strings.TrimPrefix(url, baseURL) })
	}
	assert.Equal(t, map[string][]string{
		"DONE": {}, "FIRST": {}, "SECOND": {"FIRST"}, "NO-MILESTONE": {"FIRST", "SECOND"},
		"CHILD-1": {"FIRST"}, "CHILD-2": {"FIRST", "CHILD-1"},
		"ALONE": {}, "OTHER": {},
	}, got)
}

func TestProject(t *testing.T) {
	item, got := pollOne(t, projectSettings, aProject(nil))
	assert.Equal(t, object{
		"id": "p1", "url": "https://linear.app/acme/project/export-0a1b", "name": "Export", "status": "In Progress", "status_type": "started",
		"lead": "ann", "labels": []any{"ready"}, "priority": 1.0, "open_issues": 2.0,
	}, got)
	assert.Equal(t, "p1", item.ID)
	assert.Equal(t, "Export", item.Name)
	assert.Equal(t, "project", item.Type)
	assert.Equal(t, "https://linear.app/acme/project/export-0a1b", item.Link())
}

func TestPollReadsAllPages(t *testing.T) {
	src, requests := serve(t, http.StatusOK, page("next", anIssue(nil)), page("", anIssue(object{"url": baseURL + "ABC-2/x"})))
	items, err := src.Poll(t.Context(), trigger(issueSettings))
	require.NoError(t, err)
	assert.Equal(t, []string{baseURL + "ABC-1", baseURL + "ABC-2"}, lo.Map(items, func(item model.Item, _ int) string { return item.ID }))

	require.Len(t, *requests, 2)
	assert.Equal(t, "k3y-k3y", (*requests)[0].authorization)
	assert.Contains(t, (*requests)[0].body, `"variables":{"filter":{"labels":{"name":{"eq":"ready"}}}}`)
	assert.Contains(t, (*requests)[1].body, `"after":"next"`)
}

func TestPollAsksForTheRightKind(t *testing.T) {
	for settings, want := range map[string]string{issueSettings: "issues(filter: $filter", projectSettings: "projects(filter: $filter"} {
		src, requests := serve(t, http.StatusOK, page(""))
		items, err := src.Poll(t.Context(), trigger(settings))
		require.NoError(t, err)
		assert.Empty(t, items)
		assert.Contains(t, (*requests)[0].body, want)
	}
}

func TestPollUsesID(t *testing.T) {
	src, _ := serve(t, http.StatusOK, page("", anIssue(nil)))
	asked := trigger(issueSettings)
	asked.ID = mock.Template(func(model.Item, string) (string, error) { return "mine", nil })
	items, err := src.Poll(t.Context(), asked)
	require.NoError(t, err)
	assert.Equal(t, "mine", items[0].ID)
}

func TestPollFails(t *testing.T) {
	manyBlockers := nodes()
	manyBlockers["pageInfo"] = object{"hasNextPage": true}
	for name, test := range map[string]struct {
		status int
		answer any
		want   string
	}{
		"wrong key":         {http.StatusUnauthorized, object{"errors": []any{object{"message": "not authenticated"}}}, "Linear answered 401 Unauthorized: not authenticated"},
		"wrong filter":      {http.StatusBadRequest, object{"errors": []any{object{"message": `Field "lable" is not defined`}}}, `Field "lable" is not defined`},
		"no URL":            {http.StatusOK, page("", object{}), "without a URL"},
		"too many blockers": {http.StatusOK, page("", anIssue(object{"inverseRelations": manyBlockers})), "ABC-1 has more than 50 relations"},
	} {
		t.Run(name, func(t *testing.T) {
			src, _ := serve(t, test.status, test.answer)
			items, err := src.Poll(t.Context(), trigger(issueSettings))
			require.ErrorContains(t, err, test.want)
			assert.ErrorContains(t, err, "trigger items")
			assert.NotContains(t, err.Error(), "k3y-k3y")
			assert.Nil(t, items)
		})
	}
}

func TestPollNeedsAKey(t *testing.T) {
	src, requests := serve(t, http.StatusOK, page(""))
	asked := trigger(issueSettings)
	asked.Identity.Env = nil
	_, err := src.Poll(t.Context(), asked)
	require.ErrorContains(t, err, "the identity me has no LINEAR_API_KEY")
	assert.Empty(t, *requests)
}

func TestCheck(t *testing.T) {
	src := New(slog.New(slog.DiscardHandler), Config{})
	for _, good := range []string{issueSettings, projectSettings} {
		assert.NoError(t, src.Check([]byte(good)), good)
	}
	for settings, want := range map[string]string{
		`{}`:            "issues or projects",
		`{"issues":{}}`: "whole workspace",
		`{"issues":{"a":{}},"projects":{"a":{}}}`: "issues or projects",
		`{"issues":"team:ABC"}`:                   "issues cannot be a string",
		`{"isues":{"a":{}}}`:                      "isues",
	} {
		assert.ErrorContains(t, src.Check([]byte(settings)), want, settings)
	}
}
