package model

import (
	"cmp"
	"time"
)

// Snapshot is everything the engine decides from.
type Snapshot struct {
	Config Config
	Polls  map[string]Poll // trigger name
	Active []Run
	State  State
	Now    time.Time
	Hurry  map[string]bool // rule names; a person wants them to run now, so their items do not settle and do not wait for a retry
}

// ActionKind says what the loop has to do.
type ActionKind string

const (
	ActionStart ActionKind = "start"
	ActionStop  ActionKind = "stop"
	ActionStuck ActionKind = "stuck"
	ActionAsk   ActionKind = "ask" // the rule has a question itself, Reason is its text; the state has it already
)

// Action is one thing the loop has to do. RunID is only set for a stop.
type Action struct {
	Kind   ActionKind
	Rule   Rule
	Item   Item
	Key    string
	RunID  string
	Reason string
	Forced bool // only for a start: a person wanted it, whatever the conditions say
	// Session is only for a start: what an earlier run named.
	Session string
	Said    []Said // only for a start: earlier questions of the rule about the item, with their answers
}

// VerdictState says what happens with an item in a rule.
type VerdictState string

const (
	VerdictStart    VerdictState = "start"
	VerdictRunning  VerdictState = "running"
	VerdictWaits    VerdictState = "waits"    // some parts of when are true
	VerdictNoMatch  VerdictState = "no match" // no part of when is true
	VerdictDone     VerdictState = "done"
	VerdictStuck    VerdictState = "stuck"
	VerdictAsks     VerdictState = "asks" // its last run has a question that nobody answered yet
	VerdictSettling VerdictState = "settling"
	VerdictRetry    VerdictState = "retry"
	VerdictLimit    VerdictState = "limit"
	VerdictUsage    VerdictState = "usage" // max_usage_per_day is reached
	VerdictPaused   VerdictState = "paused"
	VerdictSkipped  VerdictState = "skipped"
	VerdictPoll     VerdictState = "poll" // waits for the next poll
	VerdictError    VerdictState = "error"
)

// Verdict is the decision about one item in one rule, with the reason.
type Verdict struct {
	Rule   string
	ItemID string
	Name   string `json:",omitempty"` // of the item, for people
	Key    string
	State  VerdictState
	Why    string
	// Missing are the false parts of when, as written, with the current values.
	Missing []string `json:",omitempty"`
}

// Label is the item as people see it.
func (v Verdict) Label() string { return cmp.Or(v.Name, v.ItemID) }

// Queued says what an item waits for that will start by itself. Its conditions are true.
func (v Verdict) Queued() (reason string, queued bool) {
	switch v.State {
	case VerdictSettling:
		return "settles " + v.Why, true
	case VerdictRetry:
		return "retries " + v.Why, true
	case VerdictLimit:
		return "no free slot, " + v.Why, true
	case VerdictUsage:
		return "used up, " + v.Why, true
	case VerdictPaused:
		return "paused " + v.Why, true
	default:
		return "", false
	}
}

// Decision is the answer of the engine.
type Decision struct {
	State    State
	Actions  []Action
	Verdicts []Verdict
	Next     time.Time // when the time alone changes the decision, zero = never
}
