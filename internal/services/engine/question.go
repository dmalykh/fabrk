package engine

import (
	"crypto/sha256"
	"encoding/base32"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// keepQuestions is how long the questions about an item stay when it left its trigger. A channel can be the reason:
// its label can take the item out of a query. Without its answer the work would begin again and ask the same.
const keepQuestions = 7 * 24 * time.Hour

// newQuestion makes one that comes from no run. Its id depends only on what is asked and when, because the engine has no side effects.
func (d *decision) newQuestion(rule model.Rule, item model.Item, kind model.QuestionKind, text string) model.Question {
	const length = 12 // as the id of a run
	sum := sha256.Sum256([]byte(strings.Join([]string{string(kind), rule.Name, item.ID, d.in.Now.Format(time.RFC3339Nano)}, "\x00")))
	return model.Question{
		ID: strings.ToLower(base32.StdEncoding.EncodeToString(sum[:]))[:length], Kind: kind, Rule: rule.Name, ItemID: item.ID, Name: item.Name, Link: item.Link(), Item: item.Raw,
		Text: text, Asked: d.in.Now,
	}
}

// decideQuestion is for a rule that only asks. It starts nothing, so it needs no slot, and it holds back no other rule.
func (d *decision) decideQuestion(rule model.Rule, poll model.Poll, item model.Item, verdict newVerdict) model.Verdict {
	entry := d.entry(rule.Name, item.ID)
	question, open := entry.Open()
	if open && question.Kind != model.AskedByRule { // the rule had a command before
		entry, open = d.withdraw(entry), false
		d.setEntry(rule.Name, item.ID, entry)
	}
	if !poll.OK || !poll.Started.After(d.state.LastEnd[item.ID]) {
		if open {
			return verdict(model.VerdictAsks, "%s", question.Text)
		}
		return verdict(model.VerdictPoll, "waiting for a poll")
	}
	wanted, err := match(rule.When, item)
	if err != nil {
		return verdict(model.VerdictError, "when: %s", err)
	}
	if !wanted {
		d.withdraw(entry)
		delete(d.state.Entries[rule.Name], item.ID)
		return unwanted(rule, item, verdict)
	}
	if err := d.updateKey(rule, item); err != nil {
		return verdict(model.VerdictError, "key: %s", err)
	}
	if d.in.Hurry[rule.Name] {
		d.skipPauses(rule, item.ID)
	}
	text, err := rule.Question.Render(item, "")
	if err != nil {
		return verdict(model.VerdictError, "question: %s", err)
	}
	entry = d.entry(rule.Name, item.ID)
	settled := entry.KeySince.Add(rule.Settle)
	switch {
	case open:
		if question.Channel == "" { // nobody got it yet, so it can still say what is true now
			entry.Questions = slices.Clone(entry.Questions)
			entry.Questions[len(entry.Questions)-1].Text = text
		} else {
			text = question.Text
		}
	case slices.Contains(entry.Done, entry.Key):
		return verdict(model.VerdictDone, "answered")
	case d.in.Now.Before(settled):
		d.wakeAt(settled)
		return verdict(model.VerdictSettling, "until %s", clock(settled))
	default:
		entry.Questions = []model.Question{d.newQuestion(rule, item, model.AskedByRule, text)}
		d.actions = append(d.actions, model.Action{Kind: model.ActionAsk, Rule: rule, Item: item, Key: entry.Key, Reason: text})
	}
	d.setEntry(rule.Name, item.ID, entry)
	return verdict(model.VerdictAsks, "%s", text)
}

// outlives says if an entry stays for a while when its item is gone, see keepQuestions. The question of a rule stays only when
// its channel has it. Otherwise it is about something that is over, and nothing is lost.
func outlives(entry model.Entry) bool {
	return lo.SomeBy(entry.Questions, func(question model.Question) bool {
		return question.Kind != model.AskedByRule || question.Channel != ""
	})
}

// ask keeps the question of a run. The run did not fail, and it did not finish the work either.
func (d *decision) ask(entry model.Entry, run model.Run, text string) model.Entry {
	entry.Failures, entry.LastFailure, entry.RetryAt = 0, "", time.Time{}
	entry.Questions = append(slices.Clone(entry.Questions), model.Question{
		ID: run.ID, Rule: run.Rule, ItemID: run.ItemID, Name: run.ItemName, Link: model.Item{ID: run.ItemID, Raw: run.Item}.Link(), Item: run.Item,
		Text: text, Asked: d.in.Now, Forced: run.Forced,
	})
	return entry
}

// Answer closes a question. Its rule then starts again, as soon as its conditions and the limits allow it. A rule that only asks is done.
func (e *Engine) Answer(in model.Snapshot, answer model.Answer) model.Decision {
	d := newDecision(in)
	question, open := lo.Find(d.state.Asking(), func(question model.Question) bool { return question.ID == answer.ID })
	if !open {
		return d.result()
	}
	entry := d.withdraw(d.entry(question.Rule, question.ItemID))
	switch question.Kind {
	case model.AskedByRule:
		d.setEntry(question.Rule, question.ItemID, finish(entry, entry.Key))
		return d.result()
	case model.AskedStuck:
		entry = free(entry)
	}
	question.Answer, question.Answered, question.Item = answer.Text, d.in.Now, nil
	entry.Questions = append(entry.Questions, question)
	entry.Forced = entry.Forced || question.Forced
	d.setEntry(question.Rule, question.ItemID, entry)
	return d.result()
}

// withdraw takes the open question out, and lets its channel know when it was delivered.
func (d *decision) withdraw(entry model.Entry) model.Entry {
	question, open := entry.Open()
	if !open {
		return entry
	}
	if question.Channel != "" {
		question.Item = nil
		d.state.Closing = append(d.state.Closing, question)
	}
	entry.Questions = slices.Clone(entry.Questions[:len(entry.Questions)-1])
	return entry
}

// awaitAnswer holds an item while a run has a question, whatever when says: only an answer, a person who starts it
// all the same, or done_when ends this. The key does not either, because the question itself can change it.
// A rule that gave up and asked waits in the same way, but it does not hold back the other rules.
func (d *decision) awaitAnswer(rule model.Rule, poll model.Poll, item model.Item, verdict newVerdict) (waits model.Verdict, held bool) {
	entry := d.entry(rule.Name, item.ID)
	if entry.Forced {
		return model.Verdict{}, false
	}
	question, open := entry.Open()
	raised := question.Kind == model.AskedStuck && entry.StuckOnMax && !reachedMax(rule, entry)
	if open && (raised || question.Kind == model.AskedByRule) { // the limit was raised, or the rule has a command now
		entry, open = d.withdraw(entry), false
		d.setEntry(rule.Name, item.ID, entry)
	}
	if open {
		fresh := poll.OK && poll.Started.After(d.state.LastEnd[item.ID])
		if fresh && rule.DoneWhen != nil && !question.Forced {
			if done, err := rule.DoneWhen.Match(item); err == nil && done {
				entry = d.withdraw(entry)
				entry.Stuck, entry.StuckOnMax = "", false
				d.setEntry(rule.Name, item.ID, entry)
				return model.Verdict{}, false
			}
		}
		if question.Kind == model.AskedStuck {
			return verdict(model.VerdictStuck, "%s", entry.Stuck), true
		}
		return verdict(model.VerdictAsks, "%s", question.Text), true
	}
	for _, other := range d.in.Config.Rules {
		if model.SameGroup(other.Name, rule.Name) {
			continue
		}
		if question, open := d.entry(other.Name, item.ID).Open(); open && question.Kind == model.AskedByRun {
			return verdict(model.VerdictWaits, "%s waits for an answer", other.Name), true
		}
	}
	return model.Verdict{}, false
}

// said has the answers for the next run.
func said(entry model.Entry) []model.Said {
	return lo.Map(entry.Questions, func(question model.Question, _ int) model.Said {
		return model.Said{Question: question.Text, Asked: question.Asked, Answer: question.Answer, Answered: question.Answered}
	})
}
