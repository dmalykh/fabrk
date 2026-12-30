// Package model has the data of fabrk.
package model

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// VariablePrefix marks environment variables that hold values of HCL variables.
const VariablePrefix = "FABRK_VAR_"

// Condition is a true or false expression about an item.
type Condition interface {
	Match(item Item) (bool, error)
	// Explain returns the parts between && at the top level.
	Explain(item Item) []Part
}

// Part is one part of a condition, as written, with the current values of the item.
type Part struct {
	OK   bool
	Text string
}

// Template is a text with values of an item and a run.
type Template interface {
	Render(item Item, runID string) (string, error)
}

// Config is the configuration of one project directory.
type Config struct {
	Dir         string // absolute, symlinks resolved
	MaxParallel int
	RetryPauses []time.Duration // the last one repeats
	CloseAfter  time.Duration
	OnStuck     Template // nil when not set
	Sources     []Source
	Channels    []Channel
	Rules       []Rule // file name order, then order in the file
	Secrets     []string
}

// Identity is a named set of environment variables.
type Identity struct {
	Name string
	Env  map[string]string
}

// Environ returns base without the values of HCL variables, plus the variables of the identity.
func (i Identity) Environ(base []string) []string {
	environ := slices.DeleteFunc(slices.Clone(base), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		_, replaced := i.Env[name]
		return replaced || strings.HasPrefix(name, VariablePrefix)
	})
	for name, value := range i.Env {
		environ = append(environ, name+"="+value)
	}
	return environ
}

// Source is a command that prints items, or a driver that knows how to get them.
type Source struct {
	Name      string
	Command   string          // empty with a driver
	Driver    string          // empty with a command
	Settings  json.RawMessage // of the driver, an object
	Dir       string
	Identity  Identity
	ID        Template  // nil when not set: the driver knows it
	ItemName  Template  // nil when not set: the driver knows it, or items have no name
	ItemType  Template  // nil when not set: the driver knows it, or items have no type
	Parent    Template  // nil when not set: the driver knows it, or items have no parent
	Attention Condition // nil when not set: fabrk does not know which items wait for a person
	Todo      Template  // attention_text, what the person should do; nil when not set
	Every     time.Duration
	Text      []Setting // as written in the HCL, for people
}

// Setting is one attribute as written in the HCL. Its text can have many lines.
type Setting struct{ Name, Text string }

// Rule says which command runs for which items. A rule with for_each is one Rule per entry, see EntryRule.
type Rule struct {
	Name         string
	Source       string // name of the source
	Identity     Identity
	Run          Template
	Workdir      Template
	Stop         Template  // nil when not set
	When         Condition // nil when not set
	DoneWhen     Condition // nil when not set
	WhenText     string    // as written in the HCL, for people
	DoneWhenText string
	Key          Template // nil when not set: the item's id
	Settle       time.Duration
	Timeout      time.Duration // 0 = none
	Retries      int
	MaxRuns      int // 0 = no limit
	MaxParallel  int
	Interactive  bool
	Ask          string // name of the channel for its questions, empty: they are only on the screen
	Results      bool   // a rule of the same source uses the results of the others, so they are kept
	Text         RuleText
}

// RuleText is a rule as written in the HCL, for people.
type RuleText struct {
	Each     string   `json:",omitempty"` // the value of its entry in for_each
	When     []string `json:",omitempty"` // the parts between && at the top level
	DoneWhen []string `json:",omitempty"`
	Key      string   `json:",omitempty"`
	Workdir  string   `json:",omitempty"`
	Run      string   `json:",omitempty"` // can have many lines
	Stop     string   `json:",omitempty"` // too
}

// Reload is a changed configuration, or the reason why it cannot be used.
type Reload struct {
	Config Config
	Err    error
}
