package loop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// The log shows only what happens. Why an item waits is in the history and in the report.

func (h *history) tell(ctx context.Context, what, item, rule, reason string) {
	var attrs []any
	for _, attr := range [][2]string{{"item", item}, {"rule", rule}, {"reason", reason}} {
		if attr[1] != "" {
			attrs = append(attrs, attr[0], attr[1])
		}
	}
	h.logger.InfoContext(ctx, what, attrs...)
}

// firstWords keeps a long question or answer out of the log. The whole text is in the history.
func firstWords(text string) string {
	const most = 200
	if chars := []rune(text); len(chars) > most {
		return string(chars[:most]) + "…"
	}
	return text
}

func (h *history) tellEnd(ctx context.Context, event model.Event, end ending) {
	ended := end.status.Ended
	if ended.IsZero() {
		ended = now()
	}
	if event.Reason == reasonAsked {
		return // the question has its own line
	}
	took := ended.Sub(end.run.Started).Round(time.Second).String()
	if event.Reason == reasonSkipped || strings.HasPrefix(event.Reason, reasonNotReady) {
		h.tell(ctx, "end", end.run.Label(), end.run.Rule, firstWords(event.Reason))
		return
	}
	if event.Reason == reasonDone || end.status.State == model.RunExited && end.status.Code == 0 {
		h.tell(ctx, "end", end.run.Label(), end.run.Rule, took)
		return
	}
	h.tell(ctx, "failed", end.run.Label(), end.run.Rule, event.Reason+" after "+took+", run "+end.run.ID)
}

// left are the items that a rule does not start when a person wants it to run now.
var left = []struct {
	state model.VerdictState
	one   string
	many  string
}{
	{model.VerdictLimit, "waits for a free slot", "wait for a free slot"},
	{model.VerdictRunning, "is running", "are running"},
	{model.VerdictStuck, "is stuck", "are stuck"},
	{model.VerdictAsks, "waits for an answer", "wait for an answer"},
	{model.VerdictError, "has a mistake", "have a mistake"},
	{model.VerdictDone, "is done", "are done"},
	{model.VerdictUsage, "waits for max_usage_per_day", "wait for max_usage_per_day"},
	{model.VerdictPaused, "is paused", "are paused"},
	{model.VerdictSkipped, "is skipped", "are skipped"},
}

// hurriedText says what a rule did when a person wanted it to run now.
func hurriedText(started int, verdicts []model.Verdict) string {
	if len(verdicts) == 0 {
		return "nothing started, there are no items"
	}
	counts := lo.CountValuesBy(verdicts, func(verdict model.Verdict) model.VerdictState { return verdict.State })
	var parts []string
	add := func(count int, one, many string) {
		if count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count, lo.Ternary(count == 1, one, many)))
		}
	}
	add(started, "started", "started")
	add(counts[model.VerdictStart]-started, "could not start", "could not start")
	rest := len(verdicts) - counts[model.VerdictStart]
	for _, group := range left {
		add(counts[group.state], group.one, group.many)
		rest -= counts[group.state]
	}
	add(rest, "not ready", "not ready")
	if counts[model.VerdictStart] == 0 {
		parts = append([]string{"nothing started"}, parts...)
	}
	return strings.Join(parts, ", ")
}

// groups of items in the first line of a trigger; an item is in the first one that fits one of its rules.
var groups = []struct {
	name string
	fits func(verdict model.Verdict) bool
}{
	{"starting", is(model.VerdictStart)},
	{"running", is(model.VerdictRunning)},
	{"stuck", is(model.VerdictStuck)},
	{"with a mistake", is(model.VerdictError)},
	{"with a question", is(model.VerdictAsks)},
	{"settling", is(model.VerdictSettling)},
	{"queued", func(verdict model.Verdict) bool { _, queued := verdict.Queued(); return queued }},
	{"waiting", func(model.Verdict) bool { return true }},
}

func is(state model.VerdictState) func(model.Verdict) bool {
	return func(verdict model.Verdict) bool { return verdict.State == state }
}

// tellFirst counts the items of a trigger after its first poll, instead of a line for each.
func (h *history) tellFirst(ctx context.Context, cfg model.Config, triggers map[string]*triggerState, verdicts []model.Verdict) {
	for _, trigger := range cfg.Triggers {
		if !triggers[trigger.Name].first {
			continue
		}
		best := map[string]int{} // item id, index of its group
		for _, id := range h.known[trigger.Name] {
			best[id] = len(groups) - 1
		}
		for _, verdict := range verdicts {
			if ruleTrigger(cfg, verdict.Rule) != trigger.Name {
				continue
			}
			fits := slices.IndexFunc(groups, func(group struct {
				name string
				fits func(verdict model.Verdict) bool
			}) bool {
				return group.fits(verdict)
			})
			best[verdict.ItemID] = min(best[verdict.ItemID], fits)
		}
		h.tell(ctx, "trigger", trigger.Name, "", summary(best))
	}
}

func summary(best map[string]int) string {
	if len(best) == 0 {
		return "no items"
	}
	counts := make([]int, len(groups))
	for _, index := range best {
		counts[index]++
	}
	var parts []string
	for index, count := range counts {
		if count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count, groups[index].name))
		}
	}
	items := "items"
	if len(best) == 1 {
		items = "item"
	}
	return fmt.Sprintf("%d %s: %s", len(best), items, strings.Join(parts, ", "))
}

func ruleTrigger(cfg model.Config, name string) string {
	index := slices.IndexFunc(cfg.Rules, func(rule model.Rule) bool { return rule.Name == name })
	if index < 0 {
		return ""
	}
	return cfg.Rules[index].Trigger
}

// tellQueued says once that an item will start by itself, and once that a rule has a mistake.
func (h *history) tellQueued(ctx context.Context, cfg model.Config, triggers map[string]*triggerState, verdicts []model.Verdict) {
	for _, verdict := range verdicts {
		key := pair{verdict.Rule, verdict.ItemID}
		reason, queued := verdict.Queued()
		version := string(verdict.State) + " " + verdict.Key
		switch {
		case queued && h.queued[key] != version:
			h.queued[key] = version
			if !triggers[ruleTrigger(cfg, verdict.Rule)].first { // the first ones are only counted
				h.tell(ctx, lo.Ternary(verdict.State == model.VerdictSettling, "settling", "queued"), verdict.Label(), verdict.Rule, reason)
			}
		case !queued && verdict.State != model.VerdictPoll:
			delete(h.queued, key)
		}
		if mistake := verdict.Rule + ": " + verdict.Why; verdict.State == model.VerdictError && !h.mistakes[mistake] {
			h.mistakes[mistake] = true
			h.tell(ctx, "error", verdict.Label(), verdict.Rule, verdict.Why)
		}
	}
	for _, trigger := range triggers {
		trigger.first = false
	}
}
