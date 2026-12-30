package core

import "github.com/dmalykh/fabrk/internal/core/model"

// Engine decides what to do. It has no side effects and never changes its arguments.
type Engine interface {
	Decide(in model.Snapshot) model.Decision
	// Finish counts the end of a run.
	Finish(in model.Snapshot, run model.Run, status model.RunStatus) model.Decision
	// StartFailed counts a run that could not start. With final it is not tried again.
	StartFailed(in model.Snapshot, start model.Action, reason string, final bool) model.Decision
	// Retry frees a stuck item, or with Force lets any item start. Another item, or an unknown rule, changes nothing.
	Retry(in model.Snapshot, request model.Request) model.Decision
	// Act does what a person wants with items or the project. Its Verdicts are only the items that it marked as done.
	// ActPoll is not for the engine.
	Act(in model.Snapshot, request model.Request) model.Decision
	// Answer closes a question, so that its rule can go on. One that is not open changes nothing.
	Answer(in model.Snapshot, answer model.Answer) model.Decision
}
