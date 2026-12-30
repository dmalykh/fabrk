package loop

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

const reasonMarked = "a person says that it is done"

// act carries out what a person wants with items or the project.
func (s *session) act(in model.Snapshot, request model.Request) (model.State, []model.Event) {
	switch request.Act {
	case model.ActPoll:
		for _, trigger := range s.triggers {
			trigger.next = time.Time{}
		}
		s.startPolls()
		return in.State, nil
	case model.ActDone:
		if lo.SomeBy(lo.Values(s.triggers), func(trigger *triggerState) bool { return !trigger.polled && trigger.err == "" }) {
			s.later = append(s.later, request) // nobody knows the items yet
			return in.State, nil
		}
		decision := s.engine.Act(in, request)
		return decision.State, markedEvents(decision.Verdicts)
	}

	before := in.State
	after := s.engine.Act(in, request).State
	_, was := before.Skipped[request.ItemID]
	skip, is := after.Skipped[request.ItemID]
	event := model.Event{Item: request.ItemID, Name: cmp.Or(skip.Name, before.Skipped[request.ItemID].Name)}
	switch {
	case is && !was:
		event.Type = model.EventSkip
	case was && !is:
		event.Type = model.EventUnskip
	case !after.Paused.IsZero() && before.Paused.IsZero():
		event.Type = model.EventPause
	case after.Paused.IsZero() && !before.Paused.IsZero():
		event.Type = model.EventResume
	default:
		return after, nil
	}
	return after, []model.Event{event}
}

func markedEvents(marked []model.Verdict) []model.Event {
	return lo.Map(marked, func(verdict model.Verdict, _ int) model.Event {
		return model.Event{Type: model.EventDone, Rule: verdict.Rule, Item: verdict.ItemID, Name: verdict.Name, Key: verdict.Key, Reason: reasonMarked}
	})
}

func (l *Loop) MarkDone(ctx context.Context, cfg model.Config, request model.Request) ([]model.Verdict, error) {
	in, err := l.look(ctx, cfg)
	if err != nil {
		return nil, err
	}
	decision := l.engine.Act(in, request)
	if len(decision.Verdicts) == 0 {
		return nil, nil
	}
	if err := l.state.Save(ctx, decision.State); err != nil {
		return nil, err
	}
	for _, event := range markedEvents(decision.Verdicts) {
		event.Time = now()
		if err := l.state.Append(ctx, event); err != nil {
			return decision.Verdicts, err
		}
	}
	return decision.Verdicts, nil
}

func (s *session) skipReports() []model.SkipReport {
	return lo.Map(slices.Sorted(maps.Keys(s.state.Skipped)), func(id string, _ int) model.SkipReport {
		skip := s.state.Skipped[id]
		return model.SkipReport{ItemID: id, Name: skip.Name, Since: skip.Since}
	})
}
