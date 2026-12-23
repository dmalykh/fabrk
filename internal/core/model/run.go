package model

import (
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
	Key         string
	Command     string
	Stop        string
	Workdir     string
	Interactive bool
	Timeout     time.Duration
	Started     time.Time
	Item        json.RawMessage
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
}
