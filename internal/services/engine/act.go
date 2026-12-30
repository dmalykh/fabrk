package engine

import (
	"maps"
	"slices"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

func (e *Engine) Act(in model.Snapshot, request model.Request) model.Decision {
	d := newDecision(in)
	switch request.Act {
	case model.ActDone:
		d.markDone(request)
		// The end of one rule can let the next one start, and nobody wants that when everything is done.
		for before := 0; request.All && len(d.verdicts) > before; {
			before = len(d.verdicts)
			d.markDone(request)
		}
	case model.ActSkip:
		d.skip(request.ItemID)
	case model.ActUnskip:
		delete(d.state.Skipped, request.ItemID)
	case model.ActPause:
		if d.state.Paused.IsZero() {
			d.state.Paused = in.Now
		}
	case model.ActResume:
		d.state.Paused = model.State{}.Paused
	}
	return d.result()
}

// markDone looks at the items as they are now: a rule that does not want one has nothing to finish.
func (d *decision) markDone(request model.Request) {
	for _, rule := range d.in.Config.Rules {
		if request.Rule != "" && request.Rule != rule.Name {
			continue
		}
		for _, item := range d.in.Polls[rule.Trigger].Items {
			if request.All || request.ItemID == item.ID {
				d.markItem(rule, item, request.All)
			}
		}
	}
}

func (d *decision) markItem(rule model.Rule, item model.Item, all bool) {
	_, skipped := d.state.Skipped[item.ID]
	if skipped || lo.ContainsBy(d.in.Active, func(run model.Run) bool { return run.Rule == rule.Name && run.ItemID == item.ID }) {
		return
	}
	item = d.withRuns(rule, item)
	if wanted, err := match(rule.When, item); err != nil || !wanted {
		return
	}
	if rule.DoneWhen != nil {
		if done, err := rule.DoneWhen.Match(item); err != nil || done {
			return
		}
	}
	if d.updateKey(rule, item) != nil {
		return
	}
	entry := d.entry(rule.Name, item.ID)
	_, asks := entry.Open()
	if slices.Contains(entry.Done, entry.Key) || all && (asks || entry.Stuck != "") { // these would not start by themselves
		return
	}
	entry = free(d.withdraw(entry))
	count := entry.Finished
	entry = finish(entry, entry.Key)
	entry.Finished, entry.Unclear, entry.Lost, entry.Forced = count, false, false, false // max_runs counts only runs
	d.setEntry(rule.Name, item.ID, entry)
	d.verdicts = append(d.verdicts, model.Verdict{Rule: rule.Name, ItemID: item.ID, Name: item.Name, Key: entry.Key, State: model.VerdictDone})
}

// skip takes an item out for all rules. Its open questions need no answer any more.
func (d *decision) skip(itemID string) {
	if _, known := d.state.Skipped[itemID]; known {
		return
	}
	skip := model.Skip{Since: d.in.Now}
	for _, poll := range d.in.Polls {
		if item, found := lo.Find(poll.Items, func(item model.Item) bool { return item.ID == itemID }); found {
			skip.Name = item.Name
		}
	}
	d.state.Skipped[itemID] = skip
	for _, name := range slices.Sorted(maps.Keys(d.state.Entries)) {
		if entry, known := d.state.Entries[name][itemID]; known {
			entry.Forced = false
			d.setEntry(name, itemID, d.withdraw(entry))
		}
	}
}

// remark is a text of a person for the next run. The command reads it where it finds answers.
func (d *decision) remark(rule model.Rule, itemID string, entry model.Entry, text string) model.Entry {
	entry = d.withdraw(entry) // only the last question can be open
	question := d.newQuestion(rule, model.Item{ID: itemID}, model.AskedByRun, "")
	question.Answer, question.Answered = text, d.in.Now
	entry.Questions = append(slices.Clone(entry.Questions), question)
	return entry
}
