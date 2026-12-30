package loop

import (
	"context"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// hurry returns the rules that a person wants to run now, as soon as their trigger was asked again.
func (s *session) hurry() map[string]bool {
	ready := map[string]bool{}
	for name, since := range s.hurried {
		rule, known := lo.Find(s.cfg.Rules, func(rule model.Rule) bool { return rule.Name == name })
		if !known {
			delete(s.hurried, name)
			continue
		}
		if !s.triggers[rule.Trigger].asked.Before(since) {
			ready[name] = true
		}
	}
	return ready
}

// running counts the runs of each rule.
func (s *session) running() map[string]int {
	return lo.CountValuesBy(s.active, func(run model.Run) string { return run.Rule })
}

// tellHurried writes what came of it. The screen shows it to the person who asked.
func (s *session) tellHurried(ctx context.Context, hurry map[string]bool, before map[string]int, verdicts []model.Verdict) {
	after := s.running()
	for _, rule := range s.cfg.Rules {
		if !hurry[rule.Name] {
			continue
		}
		delete(s.hurried, rule.Name)
		text := "the trigger " + rule.Trigger + " cannot be asked"
		if s.triggers[rule.Trigger].err == "" {
			text = hurriedText(after[rule.Name]-before[rule.Name], lo.Filter(verdicts, func(verdict model.Verdict, _ int) bool { return verdict.Rule == rule.Name }))
		}
		s.history.add(ctx, model.Event{Type: model.EventNow, Rule: rule.Name, Identity: rule.Identity.Name, Reason: text})
		s.history.tell(ctx, "now", "", rule.Name, text)
	}
}
