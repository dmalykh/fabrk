package engine

import (
	"fmt"
	"slices"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Finish counts the end of a run as finished work, as a failure, or leaves it to the next poll.
func (e *Engine) Finish(in model.Snapshot, run model.Run, status model.RunStatus) model.Decision {
	d := newDecision(in)
	d.state.Handled[run.ID] = true
	d.state.LastEnd[run.ItemID] = in.Now
	d.spend(run, status)

	rule, known := d.rule(run.Rule)
	if !known {
		return d.result()
	}
	entry := d.withdraw(d.entry(run.Rule, run.ItemID)) // only open when the state is made again from old runs
	done, timedOut := !entry.DoneAt.IsZero(), entry.TimedOut
	entry.DoneAt, entry.TimedOut, entry.DoneBefore = time.Time{}, false, false

	if status.Note != nil && status.Note.Session != "" {
		entry.Session = status.Note.Session
	}
	notReady := entry.NotReady.Times
	entry.NotReady = model.NotReady{}

	item := model.Item{ID: run.ItemID, Raw: run.Item}
	exitedWell := rule.DoneWhen == nil && status.State == model.RunExited && status.Code == 0
	if status.Result != nil {
		entry.ResultKey, entry.Result = run.Key, status.Result // it counts only when the work is finished
	}
	_, skipped := d.state.Skipped[run.ItemID]
	switch {
	case skipped && !done && !exitedWell: // it was stopped, and says nothing about the work
	case status.Question != "" && status.State == model.RunExited && !done && !timedOut:
		entry = d.ask(entry, run, status.Question)
	case status.Note != nil && status.Note.NotReady != "" && status.State == model.RunExited && !done && !timedOut:
		entry = d.postpone(entry, status.Note.NotReady, notReady)
	case exitedWell && !timedOut && status.Problem != "":
		entry = d.fail(rule, item, run.Key, entry, fmt.Sprintf("run %s: %s", run.ID, status.Problem))
	case done, exitedWell && !timedOut:
		entry = finish(entry, run.Key)
	case timedOut:
		entry = d.uncertain(rule, item, run.Key, entry, fmt.Sprintf("run %s: timeout after %s", run.ID, run.Timeout))
	case rule.DoneWhen != nil:
		entry.Unclear, entry.Lost = true, status.Uncertain()
	case status.Uncertain():
		entry = d.uncertain(rule, item, run.Key, entry, fmt.Sprintf("run %s: %s", run.ID, describe(status)))
	default:
		entry = d.fail(rule, item, run.Key, entry, fmt.Sprintf("run %s: %s", run.ID, describe(status)))
	}
	d.setEntry(run.Rule, run.ItemID, entry)
	return d.result()
}

// StartFailed counts a run that could not start.
func (e *Engine) StartFailed(in model.Snapshot, start model.Action, reason string, final bool) model.Decision {
	d := newDecision(in)
	entry := d.entry(start.Rule.Name, start.Item.ID)
	if final {
		entry = d.stick(start.Rule, start.Item, start.Key, entry, reason)
	} else {
		entry = d.fail(start.Rule, start.Item, start.Key, entry, reason)
	}
	d.setEntry(start.Rule.Name, start.Item.ID, entry)
	return d.result()
}

// Retry frees a stuck item, and what is done stays done. With Force any item starts as soon as the limits allow it.
func (e *Engine) Retry(in model.Snapshot, request model.Request) model.Decision {
	d := newDecision(in)
	entry := d.entry(request.Rule, request.ItemID)
	rule, known := d.rule(request.Rule)
	if !known || rule.Question != nil || !request.Force && entry.Stuck == "" || request.Force && !d.canStart(rule, request.ItemID) {
		return d.result()
	}
	if question, open := entry.Open(); open && question.Kind == model.AskedStuck {
		entry = d.withdraw(entry)
	}
	entry.Forced = request.Force
	if request.Force && reachedMax(rule, entry) {
		entry.Finished = 0
	}
	entry = free(entry)
	if request.Note != "" {
		entry = d.remark(rule, request.ItemID, entry, request.Note)
	}
	d.setEntry(request.Rule, request.ItemID, entry)
	return d.result()
}

// free lets a rule that gave up begin a new count.
func free(entry model.Entry) model.Entry {
	if entry.StuckOnMax {
		entry.Finished = 0
	}
	entry.Stuck, entry.StuckOnMax = "", false
	entry.Failures, entry.LastFailure, entry.RetryAt = 0, "", time.Time{}
	entry.NotReady = model.NotReady{}
	return entry
}

// canStart is false for an item that runs, or that its trigger does not have. A wish for one would come true at a moment that nobody expects.
func (d *decision) canStart(rule model.Rule, itemID string) bool {
	if lo.ContainsBy(d.in.Active, func(run model.Run) bool {
		return run.ItemID == itemID && (run.Rule == rule.Name || !model.SameGroup(run.Rule, rule.Name))
	}) {
		return false
	}
	poll, polled := d.in.Polls[rule.Trigger]
	return !polled || lo.ContainsBy(poll.Items, func(item model.Item) bool { return item.ID == itemID })
}

// resolveUnclear looks at done_when for a command that ended before done_when was seen.
// It comes before when, because finished work often makes when false too.
func (d *decision) resolveUnclear(rule model.Rule, item model.Item) error {
	entry := d.entry(rule.Name, item.ID)
	if !entry.Unclear {
		return nil
	}
	done := false
	if rule.DoneWhen != nil {
		var err error
		if done, err = rule.DoneWhen.Match(item); err != nil {
			return err
		}
	}
	const reason = "the command ended before done_when was true"
	lost := entry.Lost
	entry.Unclear, entry.Lost = false, false
	switch {
	case done:
		entry = finish(entry, entry.Key)
	case lost:
		entry = d.uncertain(rule, item, entry.Key, entry, reason)
	default:
		entry = d.fail(rule, item, entry.Key, entry, reason)
	}
	d.setEntry(rule.Name, item.ID, entry)
	return nil
}

func finish(entry model.Entry, key string) model.Entry {
	if !slices.Contains(entry.Done, key) {
		entry.Done = append(entry.Done, key)
	}
	entry.Finished++
	entry.Questions, entry.Session, entry.NotReady = nil, "", model.NotReady{}
	entry.Failures, entry.LastFailure, entry.RetryAt = 0, "", time.Time{}
	return entry
}

// uncertain is a failure in the middle of the work. The rule says if it may simply start again.
func (d *decision) uncertain(rule model.Rule, item model.Item, key string, entry model.Entry, reason string) model.Entry {
	if rule.Uncertain != model.UncertainStuck {
		return d.fail(rule, item, key, entry, reason)
	}
	entry.Failures++
	entry.LastFailure = reason
	return d.stick(rule, item, key, entry, reason+", so nobody knows how far it came")
}

// fail plans the next try, or gives up.
func (d *decision) fail(rule model.Rule, item model.Item, key string, entry model.Entry, reason string) model.Entry {
	entry.Failures++
	entry.LastFailure = reason
	if entry.Failures > rule.Retries {
		return d.stick(rule, item, key, entry, fmt.Sprintf("failed %d times, last: %s", entry.Failures, reason))
	}
	pauses := d.in.Config.RetryPauses
	entry.RetryAt = d.in.Now.Add(pauses[min(entry.Failures, len(pauses))-1])
	return entry
}

// stick gives up. With a channel a person hears of it there, and an answer starts the item again.
func (d *decision) stick(rule model.Rule, item model.Item, key string, entry model.Entry, reason string) model.Entry {
	entry.Stuck = reason
	d.actions = append(d.actions, model.Action{Kind: model.ActionStuck, Rule: rule, Item: item, Key: key, Reason: reason})
	if rule.Ask != "" {
		entry.Questions = append(slices.Clone(entry.Questions), d.newQuestion(rule, item, model.AskedStuck, rule.Name+" gave up: "+reason+". An answer here starts it again."))
	}
	return entry
}

func describe(status model.RunStatus) string {
	if status.State == model.RunLost {
		return "killed"
	}
	return fmt.Sprintf("exit %d", status.Code)
}
