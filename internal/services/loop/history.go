package loop

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// history writes what happened, and the report of what is going on.
type history struct {
	*Loop
	started      time.Time
	configLoaded time.Time
	configError  string
	known        map[string][]string        // trigger name, item ids of the last good poll
	reasons      map[pair]string            // the last written reason
	verdicts     map[string][]model.Verdict // rule name; from the last report until the first poll
	last         model.Report
	names        map[string]string // item id, name for people
	titles       map[string]string // item id; only items that have one
	types        map[string]string // too
	links        map[string]string // too
	parents      map[string]string // too
	queued       map[pair]string   // the version that the log has as queued
	mistakes     map[string]bool   // already in the log
	files        *files
}

type pair struct{ rule, item string }

func newHistory(loop *Loop, last model.Report) *history {
	h := &history{Loop: loop, files: &files{Loop: loop, broken: map[string]string{}}, started: now(), known: map[string][]string{}, reasons: map[pair]string{}, verdicts: map[string][]model.Verdict{}}
	h.names, h.queued, h.mistakes = map[string]string{}, map[pair]string{}, map[string]bool{}
	h.titles, h.types = lo.Assign(last.Titles), lo.Assign(last.Types)
	h.links, h.parents = lo.Assign(last.Links), lo.Assign(last.Parents)
	for _, trigger := range last.Triggers {
		h.known[trigger.Name] = trigger.ItemIDs
	}
	for _, verdict := range last.Verdicts {
		h.verdicts[verdict.Rule] = append(h.verdicts[verdict.Rule], verdict)
		h.names[verdict.ItemID] = verdict.Name
		if hasReason(verdict) {
			h.reasons[pair{verdict.Rule, verdict.ItemID}] = reasonText(verdict)
		}
	}
	return h
}

func (h *history) add(ctx context.Context, event model.Event) {
	event.Time = now()
	if err := h.state.Append(ctx, event); err != nil {
		h.logger.ErrorContext(ctx, "the history cannot be written", "error", err)
	}
}

// items notices what appeared in a trigger and what left it.
func (h *history) items(ctx context.Context, trigger string, items []model.Item, inLog bool) {
	ids := lo.Uniq(lo.Map(items, func(item model.Item, _ int) string { return item.ID }))
	for _, item := range items {
		h.names[item.ID] = item.Name
		setOrDelete(h.titles, item.ID, item.Title())
		setOrDelete(h.types, item.ID, item.Type)
		setOrDelete(h.links, item.ID, item.Link())
		setOrDelete(h.parents, item.ID, item.Parent)
	}
	gone, seen := lo.Difference(h.known[trigger], ids)
	for _, id := range seen {
		h.add(ctx, model.Event{Type: model.EventSeen, Item: id, Name: h.names[id]})
		if inLog {
			h.tell(ctx, "new", cmp.Or(h.names[id], id), "", "")
		}
	}
	for _, id := range gone {
		h.add(ctx, model.Event{Type: model.EventGone, Item: id, Name: h.names[id]})
		delete(h.names, id)
		delete(h.titles, id)
		delete(h.types, id)
		delete(h.links, id)
		delete(h.parents, id)
		for known := range h.reasons {
			if known.item == id {
				delete(h.reasons, known)
			}
		}
	}
	h.known[trigger] = ids
}

func setOrDelete(texts map[string]string, id, text string) {
	if text == "" {
		delete(texts, id)
		return
	}
	texts[id] = text
}

// hasReason: the other states change all the time or have their own event.
func hasReason(verdict model.Verdict) bool {
	return slices.Contains([]model.VerdictState{
		model.VerdictWaits, model.VerdictNoMatch, model.VerdictSettling, model.VerdictRetry, model.VerdictError,
	}, verdict.State)
}

func reasonText(verdict model.Verdict) string { return string(verdict.State) + ": " + verdict.Why }

func (h *history) reasonsChanged(ctx context.Context, verdicts []model.Verdict) {
	for _, verdict := range verdicts {
		key := pair{verdict.Rule, verdict.ItemID}
		switch {
		case verdict.State == model.VerdictNoMatch && h.reasons[key] == "":
			h.reasons[key] = reasonText(verdict) // most items are not wanted by most rules, so only a change is written
		case hasReason(verdict):
			if text := reasonText(verdict); h.reasons[key] != text {
				h.reasons[key] = text
				h.add(ctx, model.Event{Type: model.EventReason, Rule: verdict.Rule, Item: verdict.ItemID, Name: verdict.Name, Key: verdict.Key, Reason: text})
			}
		case verdict.State != model.VerdictPoll && verdict.State != model.VerdictLimit:
			delete(h.reasons, key)
		}
	}
}

// report adds what only the session knows, in extra, and saves the current picture when it changed, and from time to time to show that the loop is alive.
func (h *history) report(ctx context.Context, cfg model.Config, triggers map[string]*triggerState, active []model.Run, verdicts []model.Verdict, extra model.Report) {
	h.reasonsChanged(ctx, verdicts)
	h.tellQueued(ctx, cfg, triggers, verdicts)
	current := model.Report{
		Started: h.started, ConfigLoaded: h.configLoaded, ConfigError: h.configError, MaxParallel: cfg.MaxParallel, Active: slices.Clone(active),
		Titles: maps.Clone(h.titles), Types: maps.Clone(h.types), Links: maps.Clone(h.links), Parents: maps.Clone(h.parents),
		Questions: extra.Questions, Progress: extra.Progress, Skipped: extra.Skipped, Paused: extra.Paused, Usage: extra.Usage,
		Rules: lo.Map(cfg.Rules, func(rule model.Rule, index int) model.RuleReport {
			return model.RuleReport{
				Name: rule.Name, Trigger: rule.Trigger, Identity: rule.Identity.Name, DoneWhen: rule.DoneWhen != nil, Text: rule.Text, Settle: rule.Settle,
				Timeout: rule.Timeout, Retries: rule.Retries, MaxRuns: rule.MaxRuns, Once: rule.Once, MaxParallel: rule.MaxParallel, Interactive: rule.Interactive, Ask: rule.Ask, Uncertain: string(rule.Uncertain), Usage: extra.Rules[index].Usage, OnlyAsks: rule.Question != nil,
			}
		}),
	}
	byRule := lo.GroupBy(verdicts, func(verdict model.Verdict) string { return verdict.Rule })
	for _, rule := range cfg.Rules {
		if triggers[rule.Trigger].polled {
			h.verdicts[rule.Name] = byRule[rule.Name]
		}
		current.Verdicts = append(current.Verdicts, h.verdicts[rule.Name]...)
	}
	for _, trigger := range cfg.Triggers {
		status := triggers[trigger.Name]
		current.Triggers = append(current.Triggers, model.TriggerReport{
			Name: trigger.Name, Error: status.err, Polled: status.poll.Started, Next: status.next, ItemIDs: h.known[trigger.Name],
			Driver: trigger.Driver, Identity: trigger.Identity.Name, Every: trigger.Every, Text: trigger.Text,
			Rules: lo.FilterMap(cfg.Rules, func(rule model.Rule, _ int) (string, bool) { return rule.Name, rule.Trigger == trigger.Name }),
		})
	}
	current.Time = h.last.Time
	if reflect.DeepEqual(current, h.last) && now().Before(h.last.Time.Add(reportEvery)) {
		return
	}
	current.Time = now()
	err := h.state.SaveReport(ctx, current)
	h.files.note(ctx, "the report cannot be saved", err)
	if err != nil {
		return
	}
	h.last = current
}
