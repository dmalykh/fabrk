package engine

import (
	"fmt"
	"slices"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Decide looks at every item of every rule, in the order of the rules.
func (e *Engine) Decide(in model.Snapshot) model.Decision {
	d := newDecision(in)
	busy := newLoad(in)
	for _, run := range in.Active {
		d.checkActive(run)
	}
	for _, rule := range in.Config.Rules {
		poll := in.Polls[rule.Trigger]
		for _, item := range lo.UniqBy(poll.Items, func(item model.Item) string { return item.ID }) {
			d.verdicts = append(d.verdicts, d.decideItem(rule, poll, item, busy))
		}
		d.forgetGone(rule, poll, busy)
	}
	d.forgetOldEnds()
	return d.result()
}

// load counts what runs already.
type load struct {
	owners map[string][]string  // item id, rules that run it: more than one only for the entries of a for_each
	runs   map[string]model.Run // rule and item id
	rules  map[string]int       // runs per rule
	total  int                  // without interactive ones
}

func newLoad(in model.Snapshot) *load {
	busy := &load{owners: map[string][]string{}, runs: map[string]model.Run{}, rules: map[string]int{}}
	for _, run := range in.Active {
		busy.add(run.Rule, run.ItemID, run.Interactive)
		busy.runs[runKey(run.Rule, run.ItemID)] = run
		if leftOpen(in, run) {
			busy.rules[run.Rule]--
		}
	}
	return busy
}

// leftOpen: the item of a session left the trigger, so done_when can never close it. It must not hold up the other items.
func leftOpen(in model.Snapshot, run model.Run) bool {
	rule, known := lo.Find(in.Config.Rules, func(rule model.Rule) bool { return rule.Name == run.Rule })
	poll, polled := in.Polls[rule.Trigger]
	return run.Interactive && known && polled && poll.Started.After(run.Started) &&
		!lo.ContainsBy(poll.Items, func(item model.Item) bool { return item.ID == run.ItemID })
}

func runKey(rule, itemID string) string { return rule + "\x00" + itemID }

func (l *load) add(rule, itemID string, interactive bool) {
	l.owners[itemID] = append(l.owners[itemID], rule)
	l.rules[rule]++
	if !interactive {
		l.total++
	}
}

// checkActive stops a run that is finished or takes too long. It works from the run itself, so it needs neither a poll nor the rule.
func (d *decision) checkActive(run model.Run) {
	rule, known := d.rule(run.Rule)
	entry := d.entry(run.Rule, run.ItemID)
	item := model.Item{ID: run.ItemID, Raw: run.Item}

	if known && rule.DoneWhen != nil && entry.DoneAt.IsZero() {
		poll := d.in.Polls[rule.Trigger]
		current, found := lo.Find(poll.Items, func(item model.Item) bool { return item.ID == run.ItemID })
		if found && poll.OK {
			if done, err := rule.DoneWhen.Match(d.withRuns(rule, current)); err == nil {
				entry.DoneBefore = entry.DoneBefore && done
				if done && !entry.DoneBefore {
					entry.DoneAt = d.in.Now
				}
			}
		}
	}
	reason := ""
	_, skipped := d.state.Skipped[run.ItemID]
	switch {
	case skipped:
		reason = "skipped"
	case !entry.DoneAt.IsZero():
		if !d.in.Now.Before(entry.DoneAt.Add(d.in.Config.CloseAfter)) {
			reason = "done"
		}
		d.wakeAt(entry.DoneAt.Add(d.in.Config.CloseAfter))
	case run.Timeout > 0:
		if !d.in.Now.Before(run.Started.Add(run.Timeout)) {
			entry.TimedOut = true
			reason = "timeout"
		}
		d.wakeAt(run.Started.Add(run.Timeout))
	}
	if known {
		d.setEntry(run.Rule, run.ItemID, entry)
	} else {
		rule = model.Rule{Name: run.Rule}
	}
	if reason != "" {
		d.actions = append(d.actions, model.Action{Kind: model.ActionStop, Rule: rule, Item: item, Key: run.Key, RunID: run.ID, Reason: reason})
	}
}

// decideItem decides about one item in one rule.
func (d *decision) decideItem(rule model.Rule, poll model.Poll, item model.Item, busy *load) model.Verdict {
	verdict := func(state model.VerdictState, format string, args ...any) model.Verdict {
		return model.Verdict{Rule: rule.Name, ItemID: item.ID, Name: item.Name, Key: d.entry(rule.Name, item.ID).Key, State: state, Why: fmt.Sprintf(format, args...)}
	}

	if skip, skipped := d.state.Skipped[item.ID]; skipped && !slices.Contains(busy.owners[item.ID], rule.Name) {
		return verdict(model.VerdictSkipped, "since %s, until: fabrk unskip", day(skip.Since))
	}
	item = d.withRuns(rule, item)
	if rule.Question != nil {
		return d.decideQuestion(rule, poll, item, verdict)
	}
	owners := busy.owners[item.ID]
	if slices.Contains(owners, rule.Name) {
		return verdict(model.VerdictRunning, "%s", whyRunning(rule, busy.runs[runKey(rule.Name, item.ID)], item))
	}
	if other, ok := lo.Find(owners, func(owner string) bool { return !model.SameGroup(owner, rule.Name) }); ok {
		result := verdict(model.VerdictRunning, "%s is running", other)
		result.Key = ""
		return result
	}
	if err := d.restartCount(rule, item); err != nil {
		return verdict(model.VerdictError, "max_runs_key: %s", err)
	}
	if waits, held := d.awaitAnswer(rule, poll, item, verdict); held {
		return waits
	}
	if !poll.OK || !poll.Started.After(d.state.LastEnd[item.ID]) {
		return verdict(model.VerdictPoll, "waiting for a poll")
	}
	if err := d.resolveUnclear(rule, item); err != nil {
		return verdict(model.VerdictError, "done_when: %s", err)
	}

	forced := d.entry(rule.Name, item.ID).Forced
	wanted, err := match(rule.When, item)
	if err != nil && !forced {
		return verdict(model.VerdictError, "when: %s", err)
	}
	if !wanted && !forced {
		d.forgetUnwanted(rule, item.ID)
		return unwanted(rule, item, verdict)
	}
	alreadyDone := false
	if rule.DoneWhen != nil {
		alreadyDone, err = rule.DoneWhen.Match(item)
		if err != nil {
			return verdict(model.VerdictError, "done_when: %s", err)
		}
		if alreadyDone && !forced {
			return verdict(model.VerdictDone, "done_when is true")
		}
	}
	if err := d.updateKey(rule, item); err != nil {
		return verdict(model.VerdictError, "key: %s", err)
	}
	if d.in.Hurry[rule.Name] {
		d.skipPauses(rule, item.ID)
	}
	if !forced {
		if waits, held := d.holdBack(rule, item, verdict); held {
			return waits
		}
	}
	return d.decideStart(rule, item, busy, alreadyDone, verdict)
}

// unwanted says which parts of when are false.
func unwanted(rule model.Rule, item model.Item, verdict newVerdict) model.Verdict {
	parts, someTrue := missing(rule.When, item)
	result := verdict(lo.Ternary(someTrue, model.VerdictWaits, model.VerdictNoMatch), "%s", joined(parts))
	result.Missing = parts
	return result
}

// skipPauses stays in the state, so an item that finds no free slot now does not settle again later.
func (d *decision) skipPauses(rule model.Rule, itemID string) {
	entry := d.entry(rule.Name, itemID)
	entry.KeySince, entry.RetryAt, entry.NotReady.Reason = d.in.Now.Add(-rule.Settle), time.Time{}, ""
	d.setEntry(rule.Name, itemID, entry)
}

func whyRunning(rule model.Rule, run model.Run, item model.Item) string {
	why := "run " + run.ID
	if parts, _ := missing(rule.DoneWhen, item); len(parts) > 0 {
		why += ", done when: " + joined(parts)
	}
	return why
}

// updateKey starts a new count for a new key.
func (d *decision) updateKey(rule model.Rule, item model.Item) error {
	key, err := keyOf(rule, item)
	if err != nil {
		return err
	}
	entry := d.entry(rule.Name, item.ID)
	if entry.KeySince.IsZero() || entry.Key != key {
		entry.Key, entry.KeySince, entry.NotReady = key, d.in.Now, model.NotReady{}
		entry.Failures, entry.LastFailure, entry.RetryAt = 0, "", time.Time{}
		if !entry.StuckOnMax {
			entry.Stuck = ""
		}
	}
	if entry.StuckOnMax && !reachedMax(rule, entry) { // the limit was raised
		entry.Stuck, entry.StuckOnMax = "", false
	}
	d.setEntry(rule.Name, item.ID, entry)
	return nil
}

func keyOf(rule model.Rule, item model.Item) (string, error) {
	if rule.Key == nil {
		return item.ID, nil
	}
	return rule.Key.Render(item, "")
}

// restartCount begins a new count for max_runs when the item has a new max_runs_key. It comes before awaitAnswer, which then
// takes the question of a rule back that gave up.
func (d *decision) restartCount(rule model.Rule, item model.Item) error {
	if rule.MaxRunsKey == nil {
		return nil
	}
	key, err := rule.MaxRunsKey.Render(item, "")
	if err != nil {
		return err
	}
	if entry := d.entry(rule.Name, item.ID); entry.CountKey != key {
		entry.CountKey, entry.Finished = key, 0
		d.setEntry(rule.Name, item.ID, entry)
	}
	return nil
}

func reachedMax(rule model.Rule, entry model.Entry) bool {
	return rule.MaxRuns > 0 && entry.Finished >= rule.MaxRuns
}

type newVerdict func(state model.VerdictState, format string, args ...any) model.Verdict

// holdBack says why a wanted item does not start now, apart from the limits. A person can start it all the same.
func (d *decision) holdBack(rule model.Rule, item model.Item, verdict newVerdict) (waits model.Verdict, held bool) {
	entry := d.entry(rule.Name, item.ID)
	settled := entry.KeySince.Add(rule.Settle)
	switch {
	case slices.Contains(entry.Done, entry.Key):
		return verdict(model.VerdictDone, "already done"), true
	case entry.Stuck != "":
		return verdict(model.VerdictStuck, "%s", entry.Stuck), true
	case reachedMax(rule, entry):
		entry.StuckOnMax = true
		entry = d.stick(rule, item, entry.Key, entry, fmt.Sprintf("max_runs reached: %d runs", entry.Finished))
		d.setEntry(rule.Name, item.ID, entry)
		return verdict(model.VerdictStuck, "%s", entry.Stuck), true
	case d.in.Now.Before(settled):
		d.wakeAt(settled)
		return verdict(model.VerdictSettling, "until %s", clock(settled)), true
	case entry.NotReady.Reason != "":
		if d.becameReady(rule, item) {
			return model.Verdict{}, false
		}
		d.wakeAt(entry.RetryAt)
		return verdict(model.VerdictRetry, "at %s, or when the item changes, not ready: %s", clock(entry.RetryAt), entry.NotReady.Reason), true
	case d.in.Now.Before(entry.RetryAt):
		d.wakeAt(entry.RetryAt)
		return verdict(model.VerdictRetry, "at %s, after: %s", clock(entry.RetryAt), entry.LastFailure), true
	}
	return model.Verdict{}, false
}

// decideStart starts an item, or says which limit it waits for.
func (d *decision) decideStart(rule model.Rule, item model.Item, busy *load, alreadyDone bool, verdict newVerdict) model.Verdict {
	used, limit, until, reached := d.usedUp(rule)
	switch {
	case !d.state.Paused.IsZero():
		return verdict(model.VerdictPaused, "since %s, until: fabrk resume", day(d.state.Paused))
	case reached:
		again := ""
		if !until.IsZero() {
			d.wakeAt(until)
			again = ", again at " + day(until)
		}
		return verdict(model.VerdictUsage, "limit: %s of %s in 24 hours%s", rounded(used), rounded(limit), again)
	case busy.rules[rule.Name] >= rule.MaxParallel:
		return verdict(model.VerdictLimit, "limit: %d of this rule", rule.MaxParallel)
	case !rule.Interactive && busy.total >= d.in.Config.MaxParallel:
		return verdict(model.VerdictLimit, "limit: %d in total", d.in.Config.MaxParallel)
	}
	entry := d.entry(rule.Name, item.ID)
	forced := entry.Forced
	if forced { // what is known about this version is about the run before
		entry.Done, entry.Stuck, entry.StuckOnMax = lo.Without(entry.Done, entry.Key), "", false
	}
	entry = d.withdraw(entry) // a person starts it without an answer
	entry.DoneAt, entry.TimedOut, entry.Unclear, entry.Forced, entry.DoneBefore = time.Time{}, false, false, false, alreadyDone
	entry.NotReady.Reason, entry.Lost = "", false
	d.setEntry(rule.Name, item.ID, entry)
	busy.add(rule.Name, item.ID, rule.Interactive)
	d.actions = append(d.actions, model.Action{Kind: model.ActionStart, Rule: rule, Item: item, Key: entry.Key, Forced: forced, Said: said(entry), Session: entry.Session})
	return verdict(model.VerdictStart, "")
}

func clock(at time.Time) string { return at.Local().Format(time.TimeOnly) }

func day(at time.Time) string { return at.Local().Format("2 Jan 15:04") }

// forgetUnwanted removes what is known about an item whose when is false. The count for max_runs stays, or a review loop would never be stopped.
// Answers stay too: a channel can change the item, for example with a label, and then they would be lost before their run starts.
func (d *decision) forgetUnwanted(rule model.Rule, itemID string) {
	entry := d.entry(rule.Name, itemID)
	kept := model.Entry{Finished: entry.Finished, CountKey: entry.CountKey, Questions: entry.Questions}
	if rule.Once {
		kept.Done, kept.ResultKey, kept.Result = entry.Done, entry.ResultKey, entry.Result
	}
	if len(entry.Questions) > 0 {
		kept.Session = entry.Session
	}
	if entry.StuckOnMax {
		kept.Stuck, kept.StuckOnMax = entry.Stuck, true
	}
	if entry.Finished == 0 && len(entry.Questions) == 0 && len(kept.Done) == 0 {
		delete(d.state.Entries[rule.Name], itemID)
		return
	}
	d.setEntry(rule.Name, itemID, kept)
}

// forgetGone removes what is known about items that left the trigger. With once, it keeps what is done. One poll without an item is not enough:
// an answer in pages can miss one that moves while it is read, and finished work would run again.
func (d *decision) forgetGone(rule model.Rule, poll model.Poll, busy *load) {
	if !poll.OK {
		return
	}
	present := lo.SliceToMap(poll.Items, func(item model.Item) (string, bool) { return item.ID, true })
	for itemID, entry := range d.state.Entries[rule.Name] {
		_, running := busy.owners[itemID]
		switch {
		case present[itemID]:
			entry.GoneSince = time.Time{}
		case running || !poll.Started.After(d.state.LastEnd[itemID]):
			continue
		case entry.GoneSince.IsZero():
			entry.GoneSince = poll.Started
		case poll.Started.After(entry.GoneSince) && (!outlives(entry) || poll.Started.After(entry.GoneSince.Add(keepQuestions))):
			d.withdraw(entry)
			if !rule.Once || len(entry.Done) == 0 {
				delete(d.state.Entries[rule.Name], itemID)
				continue
			}
			entry = model.Entry{Done: entry.Done, GoneSince: entry.GoneSince}
		}
		d.setEntry(rule.Name, itemID, entry)
	}
}

// forgetOldEnds removes ends that are older than the last poll of every trigger.
func (d *decision) forgetOldEnds() {
	oldest := d.in.Now
	for _, trigger := range d.in.Config.Triggers {
		poll, ok := d.in.Polls[trigger.Name]
		if !ok || !poll.OK {
			return
		}
		if poll.Started.Before(oldest) {
			oldest = poll.Started
		}
	}
	for itemID, ended := range d.state.LastEnd {
		if ended.Before(oldest) {
			delete(d.state.LastEnd, itemID)
		}
	}
}
