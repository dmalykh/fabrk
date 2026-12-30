package engine

import (
	"slices"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// keepQuestions is how long the questions about an item stay when it left its source. A channel can be the reason:
// its label can take the item out of a query. Without its answer the work would begin again and ask the same.
const keepQuestions = 7 * 24 * time.Hour

// ask keeps the question of a run. The run did not fail, and it did not finish the work either.
func (d *decision) ask(entry model.Entry, run model.Run, text string) model.Entry {
	entry.Failures, entry.LastFailure, entry.RetryAt = 0, "", time.Time{}
	entry.Questions = append(slices.Clone(entry.Questions), model.Question{
		ID: run.ID, Rule: run.Rule, ItemID: run.ItemID, Name: run.ItemName, Link: model.Item{ID: run.ItemID, Raw: run.Item}.Link(), Item: run.Item,
		Text: text, Asked: d.in.Now, Forced: run.Forced,
	})
	return entry
}

// Answer closes a question. Its rule then starts again, as soon as its conditions and the limits allow it.
func (e *Engine) Answer(in model.Snapshot, answer model.Answer) model.Decision {
	d := newDecision(in)
	question, open := lo.Find(d.state.Asking(), func(question model.Question) bool { return question.ID == answer.ID })
	if !open {
		return d.result()
	}
	entry := d.withdraw(d.entry(question.Rule, question.ItemID))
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

// awaitAnswer holds an item while one of its rules has a question, whatever when says: only an answer, a person who
// starts it all the same, or done_when ends this. The key does not either, because the question itself can change it.
func (d *decision) awaitAnswer(rule model.Rule, poll model.Poll, item model.Item, verdict newVerdict) (waits model.Verdict, held bool) {
	entry := d.entry(rule.Name, item.ID)
	if entry.Forced {
		return model.Verdict{}, false
	}
	if question, open := entry.Open(); open {
		fresh := poll.OK && poll.Started.After(d.state.LastEnd[item.ID])
		if fresh && rule.DoneWhen != nil && !question.Forced {
			if done, err := rule.DoneWhen.Match(item); err == nil && done {
				d.setEntry(rule.Name, item.ID, d.withdraw(entry))
				return model.Verdict{}, false
			}
		}
		return verdict(model.VerdictAsks, "%s", question.Text), true
	}
	for _, other := range d.in.Config.Rules {
		if model.SameGroup(other.Name, rule.Name) {
			continue
		}
		if _, open := d.entry(other.Name, item.ID).Open(); open {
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
