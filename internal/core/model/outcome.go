package model

import (
	"encoding/json"
	"strings"
)

// Outcome is what came of a rule for the current version of one item.
type Outcome struct {
	OK     bool            `json:"ok"`     // the work is finished
	Ended  bool            `json:"ended"`  // finished or given up, so nothing starts by itself any more
	Result json.RawMessage `json:"result"` // what the run printed, null when there is none
}

// Outcomes are the outcomes of the other rules of a trigger, by the name of the rule.
type Outcomes map[string]Outcome

// Nested has the entries of a rule with for_each in a map of their own: ask, claude instead of ask[claude].
func (o Outcomes) Nested() (single map[string]Outcome, groups map[string]map[string]Outcome) {
	single, groups = map[string]Outcome{}, map[string]map[string]Outcome{}
	for name, outcome := range o {
		group, entry := SplitRule(name)
		if entry == "" {
			single[group] = outcome
			continue
		}
		if groups[group] == nil {
			groups[group] = map[string]Outcome{}
		}
		groups[group][entry] = outcome
	}
	return single, groups
}

// MarshalJSON writes them as a command reads them.
func (o Outcomes) MarshalJSON() ([]byte, error) {
	single, groups := o.Nested()
	all := map[string]any{}
	for name, outcome := range single {
		all[name] = outcome
	}
	for name, entries := range groups {
		all[name] = entries
	}
	return json.Marshal(all)
}

// EntryRule is the name of a rule for one entry of its for_each. The name of a block never has a bracket.
func EntryRule(group, entry string) string { return group + "[" + entry + "]" }

// SplitRule is the opposite of EntryRule. Without for_each the entry is empty.
func SplitRule(name string) (group, entry string) {
	group, entry, _ = strings.Cut(name, "[")
	return group, strings.TrimSuffix(entry, "]")
}

// SameGroup says if two rules are entries of one for_each, or the same rule. Only those may work on an item at the same time.
func SameGroup(a, b string) bool {
	first, _ := SplitRule(a)
	second, _ := SplitRule(b)
	return first == second
}
