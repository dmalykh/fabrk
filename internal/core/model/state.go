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

	Question string `json:",omitempty"` // the id of one that Answer is for; then the others are empty
	Answer   string `json:",omitempty"`
}

// Clone returns a copy that shares nothing with s. Its maps are never nil.
func (s State) Clone() State {
	clone := State{
		Entries: make(map[string]map[string]Entry, len(s.Entries)),
		LastEnd: make(map[string]time.Time, len(s.LastEnd)),
		Handled: make(map[string]bool, len(s.Handled)),
		Closing: slices.Clone(s.Closing),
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
	return clone
}
