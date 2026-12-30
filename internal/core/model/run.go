package model

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"strings"
	"time"
)

const runIDLength = 12

// Run is one started command. It is saved as run.json and never contains the environment.
type Run struct {
	ID          string
	Rule        string
	Identity    string // name
	ItemID      string
	ItemName    string `json:",omitempty"` // for people
	ItemType    string `json:",omitempty"` // for people
	Key         string
	Command     string
	Stop        string
	Workdir     string
	Interactive bool
	Timeout     time.Duration
	Started     time.Time
	Item        json.RawMessage
	Forced      bool     `json:",omitempty"` // a person started it, whatever its conditions said
	Session     string   `json:",omitempty"` // that an earlier run named, so that this one can go on with it
	Runs        Outcomes `json:"-"`          // of the other rules, for the command; they are in a file of their own
	Said        []Said   `json:"-"`          // earlier questions and answers, in a file too
}

// Label is the item as people see it.
func (r Run) Label() string { return cmp.Or(r.ItemName, r.ItemID) }

// Output is the end of one thing that a run wrote: stdout, stderr or its result.
type Output struct {
	Name string
	Text string
	Cut  bool // there is more before it
}

// NewRunID returns 12 lowercase letters and digits, so it fits in terminal names.
func NewRunID() string {
	return strings.ToLower(rand.Text())[:runIDLength]
}

// RunState says if a run is still going.
type RunState string

const (
	RunRunning RunState = "running"
	RunExited  RunState = "exited"
	RunLost    RunState = "lost" // ended without an exit code
)

// RunStatus is the state of a run. Code and Ended are only set for an exited run.
type RunStatus struct {
	State RunState
	Code  int
	Ended time.Time

	Result  json.RawMessage // what it printed, only when a rule uses it
	Problem string          // why there is no result, although a rule uses it

	Question string // what it asks a person; then its work is not finished

	Note        *Note  // the last thing it said about itself, nil when there is nothing that can be read
	NoteProblem string // why it cannot be read; while a run writes it, this is normal
}

// Uncertain says that nobody knows how far the command came: it was killed, or a signal ended it.
func (s RunStatus) Uncertain() bool {
	const signals = 128 // a shell adds the number of the signal to it
	return s.State == RunLost || s.State == RunExited && s.Code > signals
}

// Note is what a command says about its run, in the file FABRK_STATUS. Everything in it is optional.
type Note struct {
	NotReady string `json:"not_ready,omitempty"` // why the item cannot be worked on yet; then the run is no failure
	Progress string `json:"progress,omitempty"`  // for people, while it runs
	Session  string `json:"session,omitempty"`   // for the next run of the rule about the item

	Usage *float64 `json:"usage,omitempty"` // of the whole run until now, in the unit of max_usage_per_day; nil when it does not say
}
