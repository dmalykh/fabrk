package model

import (
	"encoding/json"
	"maps"
	"slices"
	"time"
)

// State is what fabrk remembers between polls and restarts.
type State struct {
	Entries map[string]map[string]Entry // rule name, item id
	LastEnd map[string]time.Time        // item id
	Handled map[string]bool             // run ids whose end is counted
	Closing []Question                  `json:",omitempty"` // delivered, but no answer is needed any more; their channels do not know it yet
	Skipped map[string]Skip             `json:",omitempty"` // item id; also of items that left their trigger
	Paused  time.Time                   `json:",omitzero"`  // since when a person wants that nothing starts, zero = no
	Usage   []Spent                     `json:",omitempty"` // of the last 24 hours
	Usual   map[string]float64          `json:",omitempty"` // rule name, what one run needs on average
}

// Spent is what one run used.
type Spent struct {
	At     time.Time
	Rule   string
	Amount float64
	Guess  bool `json:",omitempty"` // the run did not say it
}

// Skip is about an item that a person took out: no rule touches it until the person says so.
type Skip struct {
	Name  string `json:",omitempty"` // of the item, for people
	Since time.Time
}

// Entry is the state of one rule for one item.
type Entry struct {
	Done        []string // finished keys
	Key         string   // key seen last
	KeySince    time.Time
	Failures    int // for Key
	LastFailure string
	RetryAt     time.Time
	Finished    int    // for max_runs
	CountKey    string `json:",omitempty"` // what Finished is about, from max_runs_key
	Stuck       string // reason; empty = not stuck
	StuckOnMax  bool
	DoneAt      time.Time // done_when was first true for the active run
	TimedOut    bool      // the active run was stopped by its timeout
	Unclear     bool      // the command exited before done_when was seen; the next poll decides
	Forced      bool      `json:",omitempty"` // a person wants it to start, whatever its conditions say; until it does
	DoneBefore  bool      `json:",omitempty"` // done_when was already true when the active run started, so it says nothing about this run
	GoneSince   time.Time // start of the first good poll without the item; zero = it is there

	ResultKey string          `json:",omitempty"` // the key that Result is about
	Result    json.RawMessage `json:",omitempty"` // of the last run, only when a rule uses it

	Questions []Question `json:",omitempty"` // since the work was finished last; only the last one can be open

	Session  string   `json:",omitempty"` // that the last run named, until the work is finished
	Lost     bool     `json:",omitempty"` // together with Unclear: nobody knows how far the command came
	NotReady NotReady `json:",omitzero"`
}

// NotReady is about an item that its command could not work on yet. It starts again at RetryAt, or when the item changes.
type NotReady struct {
	Reason string // empty when the last run said nothing like it
	Times  int    // in a row, for Key
	Since  time.Time
	Seen   string // a hash of the item at the first poll after Since; empty until then
}

// Request is a wish of a person: try a stuck item again, start any item now, run a rule now when there is no item, ask a trigger now, or an answer.
type Request struct {
	Rule    string
	ItemID  string
	Force   bool   `json:",omitempty"` // start the item in any state
	Trigger string `json:",omitempty"` // then the others are empty

	Act  Act    `json:",omitempty"` // then only the fields that it names count
	All  bool   `json:",omitempty"` // with ActDone: every item
	Note string `json:",omitempty"` // for the next run of the item, it reads it like an answer

	Question string `json:",omitempty"` // the id of one that Answer is for; then the others are empty
	Answer   string `json:",omitempty"`
}

// Act is a wish that is about more than one start.
type Act string

const (
	ActDone   Act = "done"   // the work for the item is finished without a run; an empty Rule means all that want it now
	ActSkip   Act = "skip"   // no rule touches the item, and its command stops
	ActUnskip Act = "unskip" // the end of it
	ActPause  Act = "pause"  // nothing starts in the project
	ActResume Act = "resume" // the end of it
	ActPoll   Act = "poll"   // all triggers are asked now
)

// Clone returns a copy that shares nothing with s. Its maps are never nil.
func (s State) Clone() State {
	clone := State{
		Entries: make(map[string]map[string]Entry, len(s.Entries)),
		LastEnd: make(map[string]time.Time, len(s.LastEnd)),
		Handled: make(map[string]bool, len(s.Handled)),
		Closing: slices.Clone(s.Closing),
		Skipped: make(map[string]Skip, len(s.Skipped)),
		Paused:  s.Paused,
		Usage:   slices.Clone(s.Usage),
		Usual:   make(map[string]float64, len(s.Usual)),
	}
	for rule, entries := range s.Entries {
		clone.Entries[rule] = make(map[string]Entry, len(entries))
		for id, entry := range entries {
			entry.Done, entry.Result = slices.Clone(entry.Done), slices.Clone(entry.Result)
			entry.Questions = slices.Clone(entry.Questions)
			clone.Entries[rule][id] = entry
		}
	}
	maps.Copy(clone.LastEnd, s.LastEnd)
	maps.Copy(clone.Handled, s.Handled)
	maps.Copy(clone.Skipped, s.Skipped)
	maps.Copy(clone.Usual, s.Usual)
	return clone
}
