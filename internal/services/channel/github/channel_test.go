package github

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

type object = map[string]any

func at(day int) string { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC).Format(time.RFC3339) }

func comment(author string, day int, body string) object {
	return object{"author": object{"login": author}, "createdAt": at(day), "body": body}
}

func review(author string, day int, state, body string) object {
	return object{"author": object{"login": author}, "submittedAt": at(day), "state": state, "body": body}
}

func liked(node object, by string) object {
	node["reactions"] = object{"nodes": []any{object{"user": object{"login": by}}}}
	return node
}

type request struct {
	Query     string
	Variables object
}

// page is a GitHub with one issue.
type page struct {
	resource any
	requests []request
}

func (p *page) mutations() []request {
	var found []request
	for _, one := range p.requests {
		if strings.HasPrefix(one.Query, "mutation") {
			found = append(found, one)
		}
	}
	return found
}

func serve(t *testing.T, resource any) (*Channel, *page) {
	t.Helper()
	p := &page{resource: resource}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer t0ken", r.Header.Get("Authorization"))
		body, _ := io.ReadAll(r.Body)
		var got request
		assert.NoError(t, json.Unmarshal(body, &got))
		p.requests = append(p.requests, got)
		data := object{"resource": p.resource}
		if strings.Contains(got.Query, "addComment(") {
			data = object{"addComment": object{"commentEdge": object{"node": object{"createdAt": at(5)}}}}
		}
		_ = json.NewEncoder(w).Encode(object{"data": data})
	}))
	t.Cleanup(server.Close)
	return New(slog.New(slog.DiscardHandler), Config{URL: server.URL}), p
}

func issue(comments ...any) object {
	return object{"id": "I1", "repository": object{"label": object{"id": "L1"}}, "comments": object{"nodes": comments}}
}

func to(settings string) model.Channel {
	return model.Channel{Name: "owner", Settings: []byte(settings), Identity: model.Identity{Name: "bot", Env: map[string]string{"GH_TOKEN": "t0ken"}}}
}

const (
	labelled = `{"owner":"boss","label":"needs-owner"}`
	plain    = `{"owner":"boss"}`
)

var question = model.Question{ID: "q1", Text: "A or B?", Link: "https://github.com/o/r/issues/1", Sent: at(5)}

func TestSend(t *testing.T) {
	c, p := serve(t, issue())
	sent, err := c.Send(t.Context(), to(labelled), question)
	require.NoError(t, err)
	assert.Equal(t, at(5), sent)
	assert.Equal(t, question.Link, p.requests[0].Variables["url"])
	did := p.mutations()
	require.Len(t, did, 2)
	assert.Regexp(t, `(?s)^<!-- fabrk:question q1 -->\nA or B\?.*@boss`, did[0].Variables["body"])
	assert.Equal(t, object{"id": "I1", "label": "L1"}, did[1].Variables)

	c, p = serve(t, issue(comment("bot", 4, "<!-- fabrk:question q1 -->\nA or B?")))
	sent, err = c.Send(t.Context(), to(plain), question)
	require.NoError(t, err)
	assert.Equal(t, at(4), sent)
	assert.Empty(t, p.mutations(), "the comment is there already, and there is no label")
	assert.Equal(t, false, p.requests[0].Variables["labelled"])
}

func TestSendRefuses(t *testing.T) {
	without := issue()
	without["repository"] = object{"label": nil}
	c, p := serve(t, without)
	_, err := c.Send(t.Context(), to(labelled), question)
	assert.ErrorContains(t, err, `has no label "needs-owner"`)
	assert.Empty(t, p.mutations(), "no comment that nobody looks at")

	c, _ = serve(t, nil)
	_, err = c.Send(t.Context(), to(plain), question)
	assert.ErrorContains(t, err, "shows no issue or PR")
	_, err = c.Send(t.Context(), to(plain), model.Question{ID: "q1"})
	assert.ErrorContains(t, err, "no url")
	nobody := to(plain)
	nobody.Identity.Env = nil
	_, err = c.Send(t.Context(), nobody, question)
	assert.ErrorContains(t, err, "the identity bot has no GH_TOKEN")
}

func TestReceive(t *testing.T) {
	asked := func() object { return comment("bot", 5, "<!-- fabrk:question q1 -->\nA or B?") }
	for name, test := range map[string]struct {
		comments, reviews []any
		answer            string
	}{
		"nothing":              {[]any{asked()}, nil, ""},
		"comment":              {[]any{asked(), comment("Boss", 6, " A ")}, nil, "A"},
		"two comments":         {[]any{asked(), comment("boss", 7, "or B"), comment("boss", 6, "A")}, nil, "A\n\nor B"},
		"comment before":       {[]any{comment("boss", 3, "A"), asked()}, nil, ""},
		"comment of another":   {[]any{asked(), comment("x", 6, "A")}, nil, ""},
		"marked comment":       {[]any{asked(), comment("boss", 6, "<!-- plan -->")}, nil, ""},
		"thumbs up":            {[]any{liked(asked(), "boss")}, nil, "👍"},
		"thumbs up of another": {[]any{liked(asked(), "x")}, nil, ""},
		"thumbs up elsewhere":  {[]any{asked(), liked(comment("x", 6, "A?"), "boss")}, nil, ""},
		"words count more":     {[]any{liked(asked(), "boss"), comment("boss", 6, "B")}, nil, "B"},
		"approval":             {[]any{asked()}, []any{review("boss", 6, "APPROVED", "")}, "Approved"},
		"review with a text":   {[]any{asked()}, []any{review("boss", 6, "CHANGES_REQUESTED", "take B")}, "take B"},
		"review without text":  {[]any{asked()}, []any{review("boss", 6, "COMMENTED", "")}, ""},
		"review not sent":      {[]any{asked()}, []any{object{"author": object{"login": "boss"}, "state": "PENDING", "submittedAt": nil, "body": "A"}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			resource := issue(test.comments...)
			resource["reviews"] = object{"nodes": test.reviews}
			c, _ := serve(t, resource)
			answers, err := c.Receive(t.Context(), to(labelled), []model.Question{question})
			require.NoError(t, err)
			if test.answer == "" {
				assert.Empty(t, answers)
				return
			}
			assert.Equal(t, []model.Answer{{ID: "q1", Text: test.answer}}, answers)
		})
	}
	c, _ := serve(t, nil)
	_, err := c.Receive(t.Context(), to(plain), []model.Question{question})
	assert.ErrorContains(t, err, "does not show")
}

func TestClose(t *testing.T) {
	c, p := serve(t, issue())
	require.NoError(t, c.Close(t.Context(), to(labelled), question))
	did := p.mutations()
	require.Len(t, did, 1)
	assert.Contains(t, did[0].Query, "removeLabelsFromLabelable")
	assert.Equal(t, object{"id": "I1", "label": "L1"}, did[0].Variables)

	c, p = serve(t, nil)
	require.NoError(t, c.Close(t.Context(), to(labelled), question), "the issue is gone")
	require.NoError(t, c.Close(t.Context(), to(plain), question))
	assert.Len(t, p.requests, 1, "without a label there is nothing to ask")
}

func TestCheck(t *testing.T) {
	c := &Channel{}
	assert.NoError(t, c.Check([]byte(labelled)))
	assert.ErrorContains(t, c.Check([]byte(`{"label":"x"}`)), "owner is missing")
	assert.ErrorContains(t, c.Check([]byte(`{"owner":"x","lable":"x"}`)), `unknown field "lable"`)
	assert.ErrorContains(t, c.Check([]byte(`{"owner":["x"]}`)), "owner cannot be a array")
}

func TestDocsNameEverySetting(t *testing.T) {
	text, err := os.ReadFile("../../../../docs/channels.md")
	require.NoError(t, err)
	for _, field := range reflect.VisibleFields(reflect.TypeFor[settings]()) {
		assert.Contains(t, string(text), "\n| `"+field.Tag.Get("json")+"` |")
	}
}

func TestRemind(t *testing.T) {
	c, p := serve(t, issue(comment("bot", 4, "<!-- fabrk:question q1 -->\nA or B?")))
	require.NoError(t, c.Remind(t.Context(), to(labelled), question, 1))
	did := p.mutations()
	require.Len(t, did, 1)
	assert.Equal(t, "<!-- fabrk:reminder q1 1 -->\n@boss, this question still waits for an answer:\n\n> A or B?", did[0].Variables["body"])

	c, p = serve(t, issue(comment("bot", 4, "<!-- fabrk:reminder q1 1 -->\n@boss")))
	require.NoError(t, c.Remind(t.Context(), to(labelled), question, 1))
	assert.Empty(t, p.mutations(), "it is there already")
	require.NoError(t, c.Remind(t.Context(), to(labelled), question, 2))
	assert.Len(t, p.mutations(), 1)

	c, _ = serve(t, nil)
	assert.ErrorContains(t, c.Remind(t.Context(), to(plain), question, 1), "does not show")
}
