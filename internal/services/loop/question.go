package loop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/mask"
)

const maxCloseTries = 10 // then a channel is not told any more that a question is closed

// channelState is what the loop knows about a channel. Only one errand is on its way at a time.
type channelState struct {
	busy    bool
	next    time.Time
	tried   map[string]bool   // ids that it was asked to send or to close; a new one does not wait for next
	refused map[string]int    // closed questions, how often it failed
	unsent  map[string]string // open questions, why they are not sent yet
	err     string            // of the last errand
}

// errand is what a channel has to do now.
type errand struct {
	channel model.Channel
	closing []model.Question
	sending []model.Question
	waiting []model.Question // for an answer
	remind  map[string]int   // ids of waiting ones, the number of the reminder
}

func (e errand) isEmpty() bool { return len(e.closing)+len(e.sending)+len(e.waiting) == 0 }

// errandResult is what came of it.
type errandResult struct {
	channel string
	closed  []model.Question
	refused []model.Question // could not be closed
	sent    []model.Question // with Channel and Sent
	unsent  map[string]string

	reminded map[string]int // ids, the number of the reminder
	answers  []model.Answer
	err      error
}

// askChannels starts what the channels have to do.
func (s *session) askChannels(ctx context.Context) {
	for _, channel := range s.cfg.Channels {
		current := s.channels[channel.Name]
		if current == nil {
			current = &channelState{refused: map[string]int{}}
			s.channels[channel.Name] = current
		}
		if current.busy {
			continue
		}
		work := s.errandFor(channel)
		ids := lo.Map(append(slices.Clone(work.closing), work.sending...), func(question model.Question, _ int) string { return question.ID })
		isNew := lo.SomeBy(ids, func(id string) bool { return !current.tried[id] })
		if work.isEmpty() || !isNew && now().Before(current.next) {
			continue
		}
		current.busy = true
		current.tried = lo.SliceToMap(ids, func(id string) (string, bool) { return id, true })
		secrets := s.cfg.Secrets
		s.background.Go(func() {
			result := s.do(ctx, work, secrets)
			select {
			case s.errands <- result:
			case <-ctx.Done():
			}
		})
	}
}

func (s *session) errandFor(channel model.Channel) errand {
	work := errand{channel: channel}
	delivered, rest := lo.FilterReject(s.asking(), func(question model.Question, _ int) bool { return question.Channel == channel.Name })
	work.waiting, work.remind = delivered, map[string]int{}
	for _, question := range delivered {
		if number := channel.Reminder(question, now()); number > 0 {
			work.remind[question.ID] = number
		}
	}
	waits := lo.SliceToMap(delivered, func(question model.Question) (string, bool) { return question.ItemID, true })
	sending := map[string]bool{}
	for _, question := range rest {
		rule, _ := s.rule(question.Rule)
		// One question about an item at a time, or nobody could say which one an answer is for.
		if rule.Ask == channel.Name && !s.hasChannel(question.Channel) && !waits[question.ItemID] && !sending[question.ItemID] {
			sending[question.ItemID] = true
			work.sending = append(work.sending, question)
		}
	}
	work.closing = lo.Filter(s.state.Closing, func(question model.Question, _ int) bool {
		return question.Channel == channel.Name && !waits[question.ItemID] // another question can need the same label
	})
	return work
}

func (s *session) hasChannel(name string) bool {
	return lo.ContainsBy(s.cfg.Channels, func(channel model.Channel) bool { return channel.Name == name })
}

func (s *session) rule(name string) (model.Rule, bool) {
	return lo.Find(s.cfg.Rules, func(rule model.Rule) bool { return rule.Name == name })
}

// asking returns the open questions of the rules that still exist.
func (s *session) asking() []model.Question {
	return lo.Filter(s.state.Asking(), func(question model.Question, _ int) bool {
		_, known := s.rule(question.Rule)
		return known
	})
}

// do works in its own goroutine, so it touches nothing of the session that changes. One failure does not stop the rest.
func (s *session) do(ctx context.Context, work errand, secrets []string) errandResult {
	result := errandResult{channel: work.channel.Name, unsent: map[string]string{}, reminded: map[string]int{}}
	hidden := mask.NewWriter(io.Discard)
	hidden.Add(secrets)
	var problems []error
	for _, question := range work.closing {
		if err := s.channel.Close(ctx, work.channel, question); err != nil {
			problems = append(problems, fmt.Errorf("close the question about %s: %w", nameOf(question), err))
			result.refused = append(result.refused, question)
			continue
		}
		result.closed = append(result.closed, question)
	}
	for _, question := range work.sending {
		question.Text = hidden.Hide(question.Text) // it leaves this computer
		sent, err := s.channel.Send(ctx, work.channel, question)
		if err != nil {
			problems = append(problems, fmt.Errorf("the question about %s: %w", nameOf(question), err))
			result.unsent[question.ID] = err.Error()
			continue
		}
		question.Channel, question.Sent = work.channel.Name, sent
		result.sent = append(result.sent, question)
	}
	if len(work.waiting) > 0 {
		answers, err := s.channel.Receive(ctx, work.channel, work.waiting)
		result.answers = answers
		problems = append(problems, err)
	}
	for _, question := range work.waiting {
		number, due := work.remind[question.ID]
		answered := lo.ContainsBy(result.answers, func(answer model.Answer) bool { return answer.ID == question.ID })
		if !due || answered {
			continue
		}
		question.Text = hidden.Hide(question.Text)
		if err := s.channel.Remind(ctx, work.channel, question, number); err != nil {
			problems = append(problems, fmt.Errorf("remind of the question about %s: %w", nameOf(question), err))
			continue
		}
		result.reminded[question.ID] = number
	}
	result.err = errors.Join(problems...)
	return result
}

func nameOf(question model.Question) string { return cmp.Or(question.Name, question.ItemID) }

// takeErrands notes what the channels did. Their answers count like those of the screen.
func (s *session) takeErrands(ctx context.Context) {
	for {
		select {
		case result := <-s.errands:
			s.takeErrand(ctx, result)
		default:
			return
		}
	}
}

func (s *session) takeErrand(ctx context.Context, result errandResult) {
	current := s.channels[result.channel]
	channel, known := lo.Find(s.cfg.Channels, func(channel model.Channel) bool { return channel.Name == result.channel })
	current.busy, current.unsent = false, result.unsent
	current.next = lo.Ternary(known, now().Add(channel.Every), time.Time{})
	text := ""
	if result.err != nil {
		text = result.err.Error()
	}
	if text != current.err {
		if result.err != nil {
			s.logger.ErrorContext(ctx, "a channel failed", "channel", result.channel, "error", result.err)
		} else {
			s.logger.InfoContext(ctx, "the channel works again", "channel", result.channel)
		}
	}
	current.err = text

	state := s.state.Clone()
	done := map[string]bool{}
	for _, question := range result.closed {
		done[question.ID] = true
		delete(current.refused, question.ID)
		s.pollSoon(question.Rule) // the channel changed the item
	}
	for _, question := range result.refused {
		if current.refused[question.ID]++; current.refused[question.ID] >= maxCloseTries {
			done[question.ID] = true
			delete(current.refused, question.ID)
		}
	}
	state.Closing = lo.Reject(state.Closing, func(question model.Question, _ int) bool { return done[question.ID] })
	for _, sent := range result.sent {
		if !deliver(state, sent) {
			sent.Item = nil
			state.Closing = append(state.Closing, sent) // somebody answered in the meantime
		}
	}
	if len(state.Closing) == 0 {
		state.Closing = nil
	}
	for _, question := range state.Asking() {
		if number, reminded := result.reminded[question.ID]; reminded {
			entry := state.Entries[question.Rule][question.ItemID]
			entry.Questions[len(entry.Questions)-1].Reminded = number
		}
	}
	s.keep(ctx, state)

	for _, answer := range result.answers {
		if strings.TrimSpace(answer.Text) != "" && lo.ContainsBy(s.asking(), func(question model.Question) bool { return question.ID == answer.ID }) {
			s.requests = append(s.requests, model.Request{Question: answer.ID, Answer: strings.TrimSpace(answer.Text)})
		}
	}
}

// deliver notes in the state how a question was sent, when it is still open.
func deliver(state model.State, sent model.Question) bool {
	entry := state.Entries[sent.Rule][sent.ItemID]
	question, open := entry.Open()
	if !open || question.ID != sent.ID {
		return false
	}
	last := &entry.Questions[len(entry.Questions)-1]
	last.Channel, last.Sent, last.SentAt = sent.Channel, sent.Sent, now()
	state.Entries[sent.Rule][sent.ItemID] = entry
	return true
}

// forgetChannels lets a changed configuration try everything again at once. A channel that is gone is told nothing any more.
func (s *session) forgetChannels(ctx context.Context) {
	for _, current := range s.channels {
		current.next, current.tried = time.Time{}, nil
	}
	state := s.state.Clone()
	state.Closing = lo.Filter(state.Closing, func(question model.Question, _ int) bool { return s.hasChannel(question.Channel) })
	if len(state.Closing) == 0 {
		state.Closing = nil
	}
	s.keep(ctx, state)
}

// askEvent is about a run that ended with a question, or nothing.
func askEvent(state model.State, run model.Run) (model.Event, bool) {
	question, open := state.Entries[run.Rule][run.ItemID].Open()
	if !open || question.ID != run.ID {
		return model.Event{}, false
	}
	return model.Event{Type: model.EventAsk, Rule: run.Rule, Identity: run.Identity, Item: run.ItemID, Name: run.ItemName, Key: run.Key, RunID: run.ID, Reason: question.Text}, true
}

// answer closes a question when it is still open.
func (s *session) answer(in model.Snapshot, answer model.Answer) (model.State, []model.Event) {
	question, open := lo.Find(in.State.Asking(), func(question model.Question) bool { return question.ID == answer.ID })
	if !open {
		return in.State, nil
	}
	s.pollSoon(question.Rule)
	return s.engine.Answer(in, answer).State, []model.Event{{
		Type: model.EventAnswer, Rule: question.Rule, Identity: s.identities[question.Rule].Name, Item: question.ItemID, Name: question.Name, Reason: answer.Text,
	}}
}

func (s *session) questionReports() []model.QuestionReport {
	questions := s.asking()
	return lo.Map(questions, func(question model.Question, _ int) model.QuestionReport {
		report := model.QuestionReport{
			ID: question.ID, Rule: question.Rule, ItemID: question.ItemID, Name: question.Name, Final: question.Kind == model.AskedByRule, Text: question.Text, Asked: question.Asked, Channel: question.Channel,
		}
		if rule, _ := s.rule(question.Rule); s.channels[rule.Ask] != nil && question.Channel == "" {
			report.Problem = s.channels[rule.Ask].unsent[question.ID]
			if lo.ContainsBy(questions, func(other model.Question) bool { return other.ItemID == question.ItemID && other.Channel == rule.Ask }) {
				report.Problem = "it waits for the answer to another question about this item"
			}
		}
		return report
	})
}
