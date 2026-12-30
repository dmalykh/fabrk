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
	EventNow    EventType = "now"   // a person asked for a rule, and this is what happened
	EventAsk    EventType = "ask"   // a run ended with a question, or a rule has one
	EventAnswer EventType = "answer"
	EventDone   EventType = "done" // a person said it, no command ran
	EventSkip   EventType = "skip"
	EventUnskip EventType = "unskip"
	EventPause  EventType = "pause"
	EventResume EventType = "resume"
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
	Triggers     []TriggerReport `json:"Sources"` // the name in the files of older versions
	Verdicts     []Verdict       // every item with every rule of its trigger
	Active       []Run
	Titles       map[string]string `json:",omitempty"` // item id; only items that have one
	Types        map[string]string `json:",omitempty"` // item id; only items that have one
	Links        map[string]string `json:",omitempty"` // too
	Parents      map[string]string `json:",omitempty"` // item id, id of its parent; only items that have one
	Questions    []QuestionReport  `json:",omitempty"` // the open ones, the oldest first
	Progress     map[string]string `json:",omitempty"` // run id, what its command says; only runs that say something
	Skipped      []SkipReport      `json:",omitempty"`
	Paused       time.Time         `json:",omitzero"` // since when nothing starts
	Usage        UsageReport       `json:",omitzero"`
	Rules        []RuleReport      `json:",omitempty"`
}

// UsageReport is what the runs of the last 24 hours used, as far as they said it.
type UsageReport struct {
	Used    float64
	Max     float64 `json:",omitempty"` // 0 = no limit
	Runs    int
	Guessed int `json:",omitempty"` // of these, runs that did not say it; they count like an average one
}

// SkipReport is an item that a person took out.
type SkipReport struct {
	ItemID string
	Name   string `json:",omitempty"` // for people
	Since  time.Time
}

// QuestionReport is a question that waits for an answer.
type QuestionReport struct {
	ID      string
	Rule    string
	ItemID  string
	Name    string `json:",omitempty"` // of the item, for people
	Final   bool   `json:",omitempty"` // nothing starts after the answer
	Text    string // can have many lines
	Asked   time.Time
	Channel string `json:",omitempty"` // that delivered it
	Problem string `json:",omitempty"` // why its channel could not deliver it yet
}

// RuleReport is a rule as the loop uses it now.
type RuleReport struct {
	Name     string
	Trigger  string `json:"Source"` // the name in the files of older versions
	Identity string
	DoneWhen bool `json:",omitempty"` // the end of its command alone does not finish the work

	Text        RuleText
	Settle      time.Duration `json:",omitempty"`
	Timeout     time.Duration `json:",omitempty"` // 0 = none
	Retries     int
	MaxRuns     int         `json:",omitempty"` // 0 = no limit
	Once        bool        `json:",omitempty"`
	MaxParallel int         // 0 in a report of an older version
	Usage       UsageReport `json:",omitzero"`
	Interactive bool        `json:",omitempty"`
	Ask         string      `json:",omitempty"` // name of its channel
	Uncertain   string      `json:",omitempty"` // what happens after a run that was killed, empty in a report of an older version
	OnlyAsks    bool        `json:",omitempty"` // it has a question instead of a command
}

// TriggerReport is the current picture of a trigger.
type TriggerReport struct {
	Name    string
	Error   string // of the last poll
	Polled  time.Time
	Next    time.Time
	ItemIDs []string
	Rules   []string

	Driver   string        `json:",omitempty"` // empty with a command
	Identity string        `json:",omitempty"`
	Every    time.Duration // 0 in a report of an older version
	Text     []Setting     `json:",omitempty"`
}
