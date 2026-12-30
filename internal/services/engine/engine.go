// Package engine decides which runs start and stop. It has no side effects.
package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

var _ core.Engine = (*Engine)(nil)

// Engine is the state machine of all rules and items.
type Engine struct{}

func New() *Engine { return &Engine{} }

// decision is a decision in the making.
type decision struct {
	in       model.Snapshot
	state    model.State
	actions  []model.Action
	verdicts []model.Verdict
	next     time.Time
}

func newDecision(in model.Snapshot) *decision { return &decision{in: in, state: in.State.Clone()} }

func (d *decision) result() model.Decision {
	return model.Decision{State: d.state, Actions: d.actions, Verdicts: d.verdicts, Next: d.next}
}

// wakeAt notes when the time alone changes the decision.
func (d *decision) wakeAt(at time.Time) {
	if at.After(d.in.Now) && (d.next.IsZero() || at.Before(d.next)) {
		d.next = at
	}
}

func (d *decision) rule(name string) (model.Rule, bool) {
	return lo.Find(d.in.Config.Rules, func(rule model.Rule) bool { return rule.Name == name })
}

func (d *decision) entry(rule, itemID string) model.Entry { return d.state.Entries[rule][itemID] }

func (d *decision) setEntry(rule, itemID string, entry model.Entry) {
	if d.state.Entries[rule] == nil {
		d.state.Entries[rule] = map[string]model.Entry{}
	}
	d.state.Entries[rule][itemID] = entry
}

// match is true for a condition that is not set.
func match(condition model.Condition, item model.Item) (bool, error) {
	if condition == nil {
		return true, nil
	}
	return condition.Match(item)
}

// missing returns the false parts of a condition, and if some other part is true.
func missing(condition model.Condition, item model.Item) (texts []string, someTrue bool) {
	if condition == nil {
		return nil, true
	}
	parts := condition.Explain(item)
	someTrue = slices.ContainsFunc(parts, func(part model.Part) bool { return part.OK })
	return lo.FilterMap(parts, func(part model.Part, _ int) (string, bool) { return part.Text, !part.OK }), someTrue
}

func joined(parts []string) string { return strings.Join(parts, " and ") }
