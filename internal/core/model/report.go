package model

import (
	"cmp"
	"time"
)

// EventType says what happened.
type EventType string

const (
	EventSeen   EventType = "seen"
	EventGone   EventType = "gone"
	EventReason EventType = "reason"
	EventStart  EventType = "start"
	EventEnd    EventType = "end"
	EventStuck  EventType = "stuck"
	EventReload EventType = "reload"
	EventRetry  EventType = "retry" // a person asked for it
)

// Event is one line of the history.
type Event struct {
	Time     time.Time
	Type     EventType
	Rule     string `json:",omitempty"`
	Identity string `json:",omitempty"`
	Item     string `json:",omitempty"`
	Name     string `json:",omitempty"` // of the item, for people
	Key      string `json:",omitempty"`
	RunID    string `json:",omitempty"`
	Reason   string `json:",omitempty"`
}

// Label is the item as people see it.
func (e Event) Label() string { return cmp.Or(e.Name, e.Item) }

// Report is the current picture of the loop. It never contains an environment or a secret.
type Report struct {
	Time         time.Time
	Started      time.Time
	ConfigLoaded time.Time
	ConfigError  string // the last change could not be used
	MaxParallel  int
	Sources      []SourceReport
	Verdicts     []Verdict // every item with every rule of its source
	Active       []Run
	Titles       map[string]string `json:",omitempty"` // item id; only items that have one
	Rules        []RuleReport      `json:",omitempty"`
}

// RuleReport says where the items of a rule come from and who works on them.
type RuleReport struct {
	Name     string
	Source   string
	Identity string
	DoneWhen bool `json:",omitempty"` // the end of its command alone does not finish the work
}

// SourceReport is the current picture of a source.
type SourceReport struct {
	Name    string
	Error   string // of the last poll
	Polled  time.Time
	Next    time.Time
	ItemIDs []string
	Rules   []string
}
