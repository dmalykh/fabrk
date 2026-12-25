package github

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	askingIssues = `{"query":"org:o is:issue","question_label":"ask","questions":["ask","tool:stuck"],"owner":"boss"}`
	askingPRs    = `{"query":"org:o is:pr","question_label":"ask","questions":["ask","tool:stuck"],"owner":"boss"}`
)

func labelled(label, by string, day int) object {
	return object{"createdAt": at(day), "actor": user(by), "label": object{"name": label}}
}

func thumbsUp(node object, by string, day int) object {
	node["reactions"] = nodes(object{"createdAt": at(day), "user": user(by)})
	return node
}

// ask polls one item with the label "ask"; details is what GitHub knows about its question.
func ask(t *testing.T, settings string, details object) object {
	t.Helper()
	item := aPR(object{"id": "I1", "labels": nodes(object{"name": "ask"})})
	details["id"] = "I1"
	src, _, bodies := serve(t, http.StatusOK, page("", item), object{"data": object{"nodes": []any{details}}})
	items, err := src.Poll(t.Context(), source(settings))
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Len(t, *bodies, 2)
	assert.Contains(t, (*bodies)[1], `"ids":["I1"]`)
	return decode(t, items[0].Raw)
}

func TestQuestion(t *testing.T) {
	question := func() object { return comment(1, "bot", 5, "<!-- ask -->\nA or B?") }
	stuck := func() object { return comment(1, "bot", 5, "<!-- tool:stuck -->\nhelp") }
	byBot := nodes(labelled("other", "x", 6), labelled("ask", "bot", 4), labelled("later", "x", 9))
	verdict := func(author, state string, day int) object { return aReview(2, author, state, "a", day, "") }
	for name, test := range map[string]struct {
		settings                             string
		details                              object
		asked, by, question, answer, approve string
	}{
		"no answer":               {askingIssues, object{"comments": nodes(question())}, at(5), "bot", "ask", "", ""},
		"comment":                 {askingIssues, object{"comments": nodes(question(), comment(2, "boss", 6, "A"))}, at(5), "bot", "ask", at(6), ""},
		"newest answer":           {askingIssues, object{"comments": nodes(question(), comment(2, "boss", 6, "A"), comment(3, "Boss", 7, "B"))}, at(5), "bot", "ask", at(7), ""},
		"comment before":          {askingIssues, object{"comments": nodes(comment(2, "boss", 3, "A"), question())}, at(5), "bot", "ask", "", ""},
		"comment of another":      {askingIssues, object{"comments": nodes(question(), comment(2, "x", 6, "A"))}, at(5), "bot", "ask", "", ""},
		"marked comment":          {askingIssues, object{"comments": nodes(question(), comment(2, "boss", 6, "<!-- plan -->"))}, at(5), "bot", "ask", "", ""},
		"thumbs up":               {askingIssues, object{"comments": nodes(thumbsUp(question(), "boss", 6))}, at(5), "bot", "ask", at(6), ""},
		"thumbs up of another":    {askingIssues, object{"comments": nodes(thumbsUp(question(), "x", 6))}, at(5), "bot", "ask", "", ""},
		"thumbs up elsewhere":     {askingIssues, object{"comments": nodes(question(), thumbsUp(comment(2, "x", 6, "A?"), "boss", 7))}, at(5), "bot", "ask", "", ""},
		"a status is no question": {askingIssues, object{"comments": nodes(question(), comment(2, "boss", 6, "A"), comment(3, "bot", 7, "<!-- plan -->"))}, at(5), "bot", "ask", at(6), ""},
		"asked again":             {askingIssues, object{"comments": nodes(thumbsUp(question(), "boss", 6), comment(2, "boss", 6, "A"), comment(3, "bot", 7, "<!-- ask -->"))}, at(7), "bot", "ask", "", ""},
		"label newer":             {askingIssues, object{"comments": nodes(thumbsUp(question(), "boss", 6)), "timelineItems": nodes(labelled("ask", "bot", 8))}, at(8), "bot", "ask", "", ""},
		"label by a person":       {askingIssues, object{"comments": nodes(question()), "timelineItems": nodes(labelled("ask", "bot", 4), labelled("ask", "x", 5))}, at(5), "x", "ask", "", ""},
		"no question":             {askingIssues, object{"comments": nodes(comment(2, "boss", 6, "A"))}, "", "", "", "", ""},
		"question of the owner":   {askingIssues, object{"comments": nodes(comment(1, "boss", 5, "<!-- ask -->"))}, "", "", "", "", ""},
		"nobody set the label":    {askingIssues, object{"comments": nodes(question()), "timelineItems": nodes()}, "", "", "", "", ""},
		"PR comment":              {askingPRs, object{"comments": nodes(stuck(), comment(2, "boss", 6, "again"))}, at(5), "bot", "tool:stuck", at(6), ""},
		"PR approved":             {askingPRs, object{"comments": nodes(question()), "reviews": nodes(verdict("boss", "APPROVED", 6))}, at(5), "bot", "ask", at(6), at(6)},
		"PR approved before":      {askingPRs, object{"comments": nodes(question()), "reviews": nodes(verdict("boss", "APPROVED", 3))}, at(5), "bot", "ask", "", ""},
		"PR approved by another":  {askingPRs, object{"comments": nodes(question()), "reviews": nodes(verdict("x", "APPROVED", 6))}, at(5), "bot", "ask", "", ""},
		"PR refused":              {askingPRs, object{"comments": nodes(question()), "reviews": nodes(verdict("boss", "CHANGES_REQUESTED", 6))}, at(5), "bot", "ask", at(6), ""},
		"PR review not sent":      {askingPRs, object{"comments": nodes(question()), "reviews": nodes(object{"author": user("boss"), "state": "PENDING", "submittedAt": nil})}, at(5), "bot", "ask", "", ""},
		"question in a review":    {askingPRs, object{"reviews": nodes(thumbsUp(aReview(1, "bot", "COMMENTED", "a", 5, "<!-- ask -->"), "boss", 6))}, at(5), "bot", "ask", at(6), ""},
	} {
		t.Run(name, func(t *testing.T) {
			if test.details["timelineItems"] == nil {
				test.details["timelineItems"] = byBot
			}
			got := ask(t, test.settings, test.details)
			assert.Equal(t, test.asked, got["asked_at"], "asked_at")
			assert.Equal(t, test.by, got["asked_by"], "asked_by")
			assert.Equal(t, test.question, got["question"], "question")
			assert.Equal(t, test.answer, got["answered_at"], "answered_at")
			assert.Equal(t, test.asked != "" && test.answer == "", got["question_open"], "question_open")
			if test.settings == askingPRs {
				assert.Equal(t, test.approve, got["owner_approved_at"], "owner_approved_at")
			}
		})
	}
}

func TestNoLabelNoSecondRequest(t *testing.T) {
	src, _, bodies := serve(t, http.StatusOK, page("", aPR(object{"id": "I1"})))
	items, err := src.Poll(t.Context(), source(askingPRs))
	require.NoError(t, err)
	assert.Len(t, *bodies, 1)
	got := decode(t, items[0].Raw)
	assert.Empty(t, got["asked_at"])
	assert.Equal(t, false, got["question_open"], "else a rule for open questions looks close to every item")
}

func TestAnswersMissing(t *testing.T) {
	item := aPR(object{"id": "I1", "labels": nodes(object{"name": "ask"})})
	src, _, _ := serve(t, http.StatusOK, page("", item), object{"errors": []any{object{"message": "broken"}}})
	_, err := src.Poll(t.Context(), source(askingPRs))
	assert.ErrorContains(t, err, "broken")
}

func TestQuestionSettings(t *testing.T) {
	src := &Source{}
	for _, settings := range []string{
		`{"query":"org:o is:pr","question_label":"ask"}`,
		`{"query":"org:o is:pr","owner":"boss"}`,
		`{"query":"org:o is:pr","questions":["ask"]}`,
		`{"query":"org:o is:pr","question_label":"ask","owner":"boss","questions":[]}`,
	} {
		assert.EqualError(t, src.Check([]byte(settings)), "question_label, questions and owner belong together: set all three or none")
	}
	assert.NoError(t, src.Check([]byte(askingIssues)))
}
