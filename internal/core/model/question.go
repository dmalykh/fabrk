package model

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"
)

// Question is what a person is asked, and later the answer. Most come from a run that could not finish its work.
type Question struct {
	ID       string       // of the run that asked, or one of its own
	Kind     QuestionKind `json:",omitempty"`
	Rule     string
	ItemID   string
	Name     string          `json:",omitempty"` // of the item, for people
	Link     string          `json:",omitempty"` // the page of the item
	Item     json.RawMessage `json:",omitempty"` // as the run got it, only while the question is open
	Text     string
	Asked    time.Time
	Forced   bool      `json:",omitempty"` // a person started the run, whatever its conditions said, so the next one starts the same way
	Channel  string    `json:",omitempty"` // that delivered it, empty until then
	Sent     string    `json:",omitempty"` // what the channel needs to find it again
	SentAt   time.Time `json:",omitzero"`  // when the channel had delivered it
	Reminded int       `json:",omitempty"` // how many of the times for a reminder are over
	Answer   string    `json:",omitempty"`
	Answered time.Time `json:",omitzero"` // zero while it is open
}

// QuestionKind says where a question comes from.
type QuestionKind string

const (
	AskedByRun  QuestionKind = ""      // the item waits for the answer, also for the other rules
	AskedByRule QuestionKind = "rule"  // it is all that the rule does
	AskedStuck  QuestionKind = "stuck" // the rule gave up, an answer starts it again
)

// Answer is what a person said to the question with the id.
type Answer struct {
	ID   string
	Text string
}

// Channel is a way to a person: a command that sends questions, or a driver that knows how to do it.
type Channel struct {
	Name     string
	Dir      string // where the commands run
	Driver   string
	Settings json.RawMessage // of the driver
	Send     string
	Receive  string // empty: the answers come only from the screen or the terminal
	Identity Identity
	Every    time.Duration // between two looks for answers

	RemindAfter []time.Duration // since the question was delivered, the shortest first; empty for never
}

// Reminder returns the number of the reminder that is due now, or 0. After a long sleep only the last one is.
func (c Channel) Reminder(question Question, now time.Time) int {
	since := question.SentAt
	if since.IsZero() { // of an older version
		since = question.Asked
	}
	due := 0
	for _, after := range c.RemindAfter {
		if !now.Before(since.Add(after)) {
			due++
		}
	}
	if due <= question.Reminded {
		return 0
	}
	return due
}

// Open returns the question that waits for an answer. Only the last one can.
func (e Entry) Open() (Question, bool) {
	if len(e.Questions) == 0 || !e.Questions[len(e.Questions)-1].Answered.IsZero() {
		return Question{}, false
	}
	return e.Questions[len(e.Questions)-1], true
}

// Asking returns all open questions, the oldest first.
func (s State) Asking() []Question {
	var questions []Question
	for _, entries := range s.Entries {
		for _, entry := range entries {
			if question, open := entry.Open(); open {
				questions = append(questions, question)
			}
		}
	}
	slices.SortFunc(questions, func(a, b Question) int { return cmp.Or(a.Asked.Compare(b.Asked), cmp.Compare(a.ID, b.ID)) })
	return questions
}

// Said is a question with its answer, as a command reads it.
type Said struct {
	Question string    `json:"question"`
	Asked    time.Time `json:"asked"`
	Answer   string    `json:"answer"`
	Answered time.Time `json:"answered"`
}
