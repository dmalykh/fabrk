package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/core/model"
)

func (w *world) uses(amount float64) model.Decision {
	return w.end(model.RunStatus{State: model.RunExited, Note: &model.Note{Usage: &amount}})
}

func TestUsageOfARule(t *testing.T) {
	limited := rule("first")
	limited.MaxUsage = 10
	w := newWorld(limited, rule("second"))
	begin := func(key string) model.Decision { return w.poll(wanted("a", key)).decide() }
	begin("1")
	w.uses(6)
	first := w.Now
	w.pass(time.Hour)
	assert.Equal(t, []string{"first/a"}, starts(begin("2")))
	w.uses(6)

	decision := begin("3")
	assert.Equal(t, []string{"second/a"}, starts(decision), "another rule has no limit")
	w.exit(0)
	decision = begin("3")
	assert.Equal(t, model.VerdictUsage, verdict(t, decision, "first", "a").State)
	assert.Contains(t, verdict(t, decision, "first", "a").Why, "limit: 12 of 10 in 24 hours, again at ")
	assert.Equal(t, first.Add(24*time.Hour), decision.Next)
	assert.Empty(t, starts(w.force("first", "a").decide()), "also not when a person wants it")
	w.Now = first.Add(24 * time.Hour)
	assert.Equal(t, []string{"first/a"}, starts(w.decide()))
}

func TestUsageOfAllRules(t *testing.T) {
	w := newWorld(rule("first"), rule("second"))
	w.Config.MaxUsage = 10
	w.Config.Rules[0].MaxParallel = 5
	w.poll(wanted("a", "1")).decide()
	w.uses(4)
	w.poll(wanted("a", "1"), wanted("b", "1"), wanted("c", "1"), wanted("d", "1"))
	w.Config.Rules = w.Config.Rules[:1]
	assert.Equal(t, []string{"first/b", "first/c"}, starts(w.decide()), "one that runs counts like an average one")
	w.end(model.RunStatus{State: model.RunLost})
	w.uses(1)
	usage := w.State.Usage
	assert.Len(t, usage, 3)
	assert.Equal(t, 4.0, usage[1].Amount, "a killed run is not free")
	assert.True(t, usage[1].Guess)
	assert.InDelta(t, 3.4, w.State.Usual["first"], 0.001)

	w.pass(25 * time.Hour).poll(wanted("d", "1")).decide()
	w.uses(1)
	assert.Len(t, w.State.Usage, 1, "older ones are forgotten")
}

func TestUsageWithoutALimitCostsNothing(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	assert.Empty(t, w.State.Usage)
}
