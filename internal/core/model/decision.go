package model

import "time"

// Snapshot is everything the engine decides from.
type Snapshot struct {
	Config Config
	Polls  map[string]Poll // source name
	Active []Run
	State  State
	Now    time.Time
}

// ActionKind says what the loop has to do.
type ActionKind string

const (
	ActionStart ActionKind = "start"
	ActionStop  ActionKind = "stop"
	ActionStuck ActionKind = "stuck"
)

// Action is one thing the loop has to do. RunID is only set for a stop.
type Action struct {
	Kind   ActionKind
	Rule   Rule
	Item   Item
	Key    string
	RunID  string
	Reason string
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
	VerdictSettling VerdictState = "settling"
	VerdictRetry    VerdictState = "retry"
	VerdictLimit    VerdictState = "limit"
	VerdictPoll     VerdictState = "poll" // waits for the next poll
	VerdictError    VerdictState = "error"
)

// Verdict is the decision about one item in one rule, with the reason.
type Verdict struct {
	Rule   string
	ItemID string
	Key    string
	State  VerdictState
	Why    string
}

// Decision is the answer of the engine.
type Decision struct {
	State    State
	Actions  []Action
	Verdicts []Verdict
}
