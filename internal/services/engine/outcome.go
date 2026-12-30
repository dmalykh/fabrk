package engine

import (
	"slices"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// withRuns gives an item the outcomes of the other rules of its trigger. A rule never sees its own, also not those of the other entries of its for_each.
func (d *decision) withRuns(rule model.Rule, item model.Item) model.Item {
	if !rule.Results {
		return item
	}
	item.Runs = model.Outcomes{}
	for _, other := range d.in.Config.Rules {
		if other.Trigger == rule.Trigger && !model.SameGroup(other.Name, rule.Name) {
			item.Runs[other.Name] = d.outcome(other, item)
		}
	}
	return item
}

// outcome is about the version that the item has now: what a rule did for an older key does not count.
func (d *decision) outcome(rule model.Rule, item model.Item) model.Outcome {
	item.Runs = nil // or two rules could ask each other without an end
	key, err := keyOf(rule, item)
	if err != nil {
		return model.Outcome{}
	}
	entry := d.entry(rule.Name, item.ID)
	done := slices.Contains(entry.Done, key)
	if !done && rule.DoneWhen != nil {
		matched, err := rule.DoneWhen.Match(item)
		done = matched && err == nil
	}
	gaveUp := entry.Stuck != "" && (entry.StuckOnMax || entry.Key == key)
	outcome := model.Outcome{OK: done, Ended: done || gaveUp}
	if done && entry.ResultKey == key {
		outcome.Result = entry.Result
	}
	return outcome
}
