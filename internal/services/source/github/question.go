package github

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/samber/lo"
)

// The answers are asked only for items with the label: for every item it would cost too much of the hourly limit.
const questionQuery = `query($ids: [ID!]!) {
  nodes(ids: $ids) {
    ... on Issue {
      id
      timelineItems(last: 100, itemTypes: LABELED_EVENT) { nodes { ...labelled } }
      comments(last: 100) { nodes { createdAt ...said } }
    }
    ... on PullRequest {
      id
      timelineItems(last: 100, itemTypes: LABELED_EVENT) { nodes { ...labelled } }
      comments(last: 100) { nodes { createdAt ...said } }
      reviews(last: 100) { nodes { submittedAt state ...said } }
    }
  }
}
fragment labelled on LabeledEvent { createdAt actor { login } label { name } }
fragment said on Comment { author { login } body ... on Reactable { reactions(last: 20, content: THUMBS_UP) { nodes { createdAt user { login } } } } }`

var markerPattern = regexp.MustCompile(`^<!--\s*(.*?)\s*-->`)

type said struct {
	Author      account
	Body        string
	CreatedAt   time.Time
	SubmittedAt time.Time // only of a review; empty while it is not sent
	State       string    // only of a review
	Reactions   list[struct {
		CreatedAt time.Time
		User      account
	}]
}

// at: a review has only SubmittedAt here, a comment only CreatedAt.
func (s said) at() time.Time { return lo.Ternary(s.SubmittedAt.IsZero(), s.CreatedAt, s.SubmittedAt) }

type talkNode struct {
	ID            string
	TimelineItems list[struct {
		CreatedAt time.Time
		Actor     account
		Label     named
	}]
	Comments list[said]
	Reviews  list[said]
}

// question is a part of issue and pr. All fields are empty without a question.
type question struct {
	AskedAt    string `json:"asked_at"`
	AskedBy    string `json:"asked_by"`
	Question   string `json:"question"`
	IsOpen     bool   `json:"question_open"`
	AnsweredAt string `json:"answered_at"`

	approvedAt string // only a PR shows it
}

// askQuestions returns the questions of the items with the label, by their id.
func (s *Source) askQuestions(ctx context.Context, token string, set settings, found []itemNode) (map[string]question, error) {
	ids := lo.FilterMap(found, func(item itemNode, _ int) (string, bool) {
		return item.ID, lo.ContainsBy(item.Labels.Nodes, func(label named) bool { return set.isLabel(label.Name) })
	})
	if len(ids) == 0 {
		return nil, nil
	}
	var got struct{ Nodes []talkNode }
	if err := s.api.Ask(ctx, "Bearer "+token, questionQuery, map[string]any{"ids": ids}, &got); err != nil {
		return nil, err
	}
	return lo.SliceToMap(got.Nodes, func(node talkNode) (string, question) { return node.ID, node.question(set) }), nil
}

func (s settings) isLabel(name string) bool {
	return s.QuestionLabel != "" && strings.EqualFold(name, s.QuestionLabel)
}

func (s settings) isOwner(user account) bool { return strings.EqualFold(user.Login, s.Owner) }

// marker is the name of the question that a comment asks, or empty.
func (s settings) marker(body string) string {
	match := markerPattern.FindStringSubmatch(body)
	if match == nil || !lo.Contains(s.Questions, match[1]) {
		return ""
	}
	return match[1]
}

// question finds the newest question and what the owner said after it. A question counts from the moment when both the
// comment and the label are there, so an old answer never answers a new question.
func (n talkNode) question(set settings) question {
	talk := lo.Filter(append(n.Comments.Nodes, n.Reviews.Nodes...), func(one said, _ int) bool { return !one.at().IsZero() })
	asks := lo.Filter(talk, func(one said, _ int) bool { return !set.isOwner(one.Author) && set.marker(one.Body) != "" })
	var labelledAt time.Time
	var labelledBy string
	for _, event := range n.TimelineItems.Nodes {
		if set.isLabel(event.Label.Name) && !event.CreatedAt.Before(labelledAt) {
			labelledAt, labelledBy = event.CreatedAt, event.Actor.Login
		}
	}
	if len(asks) == 0 || labelledAt.IsZero() {
		return question{}
	}

	last := lo.MaxBy(asks, func(a, b said) bool { return a.at().After(b.at()) })
	asked := lo.MaxBy([]time.Time{last.at(), labelledAt}, time.Time.After)
	var answers, approvals []time.Time
	for _, one := range talk {
		if !set.isOwner(one.Author) || isMarked(one.Body) || !one.at().After(asked) {
			continue
		}
		answers = append(answers, one.at())
		if one.State == approved {
			approvals = append(approvals, one.at())
		}
	}
	for _, reaction := range last.Reactions.Nodes {
		if set.isOwner(reaction.User) && reaction.CreatedAt.After(asked) {
			answers = append(answers, reaction.CreatedAt)
		}
	}
	return question{
		AskedAt: stamp(asked), AskedBy: labelledBy, Question: set.marker(last.Body), IsOpen: len(answers) == 0,
		AnsweredAt: stamp(lo.MaxBy(answers, time.Time.After)), approvedAt: stamp(lo.MaxBy(approvals, time.Time.After)),
	}
}

// stamp writes the time as GitHub does, or nothing for no time.
func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}
