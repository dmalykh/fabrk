// Package mock has fakes of the core interfaces that keep everything in memory.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

var (
	_ core.Trigger    = (*Trigger)(nil)
	_ core.Runner     = (*Runner)(nil)
	_ core.StateStore = (*StateStore)(nil)
	_ core.Releases   = (*Releases)(nil)
	_ core.Channel    = (*Channel)(nil)
	_ model.Condition = (Condition)(nil)
	_ model.Condition = (Parts)(nil)
	_ model.Template  = (Template)(nil)
)

// Condition is a function used as a condition with one part.
type Condition func(item model.Item) (bool, error)

func (c Condition) Match(item model.Item) (bool, error) { return c(item) }

func (c Condition) Explain(item model.Item) []model.Part {
	ok, err := c(item)
	if err != nil {
		return []model.Part{{Text: err.Error()}}
	}
	return []model.Part{{OK: ok, Text: "condition"}}
}

// Parts is a condition that is true when all its parts are.
type Parts func(item model.Item) []model.Part

func (p Parts) Match(item model.Item) (bool, error) {
	return !slices.ContainsFunc(p(item), func(part model.Part) bool { return !part.OK }), nil
}

func (p Parts) Explain(item model.Item) []model.Part { return p(item) }

// Template is a function used as a template.
type Template func(item model.Item, runID string) (string, error)

func (t Template) Render(item model.Item, runID string) (string, error) { return t(item, runID) }

// Text is a template that is always the same.
func Text(text string) Template {
	return func(model.Item, string) (string, error) { return text, nil }
}

// Releases always has the same newest version.
type Releases struct {
	Version string
	Err     error
}

func (r *Releases) Latest(context.Context) (string, error) { return r.Version, r.Err }

// Calls is a shared list of what was called, to check the order.
type Calls struct {
	mu   sync.Mutex
	list []string
}

func (c *Calls) add(call string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, call)
}

func (c *Calls) List() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list)
}

// Trigger answers polls with PollFunc.
type Trigger struct {
	PollFunc func(ctx context.Context, src model.Trigger) ([]model.Item, error)
}

func (s *Trigger) Poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	return s.PollFunc(ctx, src)
}

// Runner remembers runs. A run goes on until End is called.
type Runner struct {
	Calls    *Calls
	StartErr func(run model.Run) error

	mu       sync.Mutex
	runs     []model.Run
	statuses map[string]model.RunStatus
	results  map[string]string
	stopped  []string
}

func (r *Runner) Start(_ context.Context, run model.Run, _ model.Identity) error {
	r.Calls.add("start")
	if r.StartErr != nil {
		if err := r.StartErr(run); err != nil {
			return err
		}
	}
	r.Add(run, model.RunStatus{State: model.RunRunning})
	return nil
}

// Stop ends the run with code 143.
func (r *Runner) Stop(_ context.Context, run model.Run, _ model.Identity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = append(r.stopped, run.ID)
	r.statuses[run.ID] = model.RunStatus{State: model.RunExited, Code: 143, Ended: time.Now()}
	return nil
}

func (r *Runner) Status(_ context.Context, run model.Run) (model.RunStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	status, ok := r.statuses[run.ID]
	if !ok {
		return model.RunStatus{}, core.ErrRunNotFound
	}
	return status, nil
}

func (r *Runner) List(context.Context) ([]model.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.runs), nil
}

func (r *Runner) Alive(context.Context, model.Run) (bool, error) { return false, nil }

func (r *Runner) Tail(context.Context, string, int64) ([]model.Output, error) {
	return nil, core.ErrRunNotFound
}

// Result returns what Print was given.
func (r *Runner) Result(_ context.Context, runID string) (json.RawMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result, ok := r.results[runID]
	if !ok {
		return nil, core.ErrRunNotFound
	}
	return json.RawMessage(result), nil
}

// Print sets the result of a run.
func (r *Runner) Print(runID, result string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.results == nil {
		r.results = map[string]string{}
	}
	r.results[runID] = result
}

func (r *Runner) Prune(context.Context, time.Time) ([]string, error) { return nil, nil }

// Add puts a run in the list, as if it was started earlier.
func (r *Runner) Add(run model.Run, status model.RunStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.statuses == nil {
		r.statuses = map[string]model.RunStatus{}
	}
	r.runs = append(r.runs, run)
	r.statuses[run.ID] = status
}

// End ends a run with an exit code.
func (r *Runner) End(runID string, code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statuses[runID] = model.RunStatus{State: model.RunExited, Code: code, Ended: time.Now()}
}

// Note is what a running command says about its run.
func (r *Runner) Note(runID string, note *model.Note) {
	r.mu.Lock()
	defer r.mu.Unlock()
	status := r.statuses[runID]
	status.Note = note
	r.statuses[runID] = status
}

// Lose ends a run without an exit code.
func (r *Runner) Lose(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statuses[runID] = model.RunStatus{State: model.RunLost}
}

// Runs returns all started runs.
func (r *Runner) Runs() []model.Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.runs)
}

// Stopped returns the ids given to Stop.
func (r *Runner) Stopped() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.stopped)
}

// StateStore keeps the state, the events and the last report.
type StateStore struct {
	Calls *Calls

	mu     sync.Mutex
	state  model.State
	events []model.Event
	report model.Report
	wishes []model.Request
}

func (s *StateStore) Load(context.Context) (model.State, error) { return s.State(), nil }

func (s *StateStore) Save(_ context.Context, state model.State) error {
	s.Calls.add("save")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state.Clone()
	return nil
}

func (s *StateStore) Append(_ context.Context, event model.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	return nil
}

func (s *StateStore) History(_ context.Context, offset int64) ([]model.Event, int64, error) {
	events := s.Events()
	return events[offset:], int64(len(events)), nil
}

func (s *StateStore) SaveReport(_ context.Context, report model.Report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.report = report
	return nil
}

func (s *StateStore) LoadReport(context.Context) (model.Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.report, nil
}

func (s *StateStore) AddRequest(_ context.Context, request model.Request) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wishes = append(s.wishes, request)
	return nil
}

func (s *StateStore) TakeRequests(context.Context) ([]model.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := s.wishes
	s.wishes = nil
	return taken, nil
}

// State returns a copy of the saved state.
func (s *StateStore) State() model.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Clone()
}

// Events returns the history.
func (s *StateStore) Events() []model.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

// Handled returns the ids of the runs whose end is counted.
func (s *StateStore) Handled() []string {
	return slices.Sorted(maps.Keys(s.State().Handled))
}

// Channel remembers what it was told, and answers what Say was given.
type Channel struct {
	mu      sync.Mutex
	err     error
	sent    []model.Question
	told    []string
	closed  []string
	answers []model.Answer
}

func (c *Channel) Send(_ context.Context, _ model.Channel, question model.Question) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return "", c.err
	}
	c.sent = append(c.sent, question)
	return "sent-" + question.ID, nil
}

func (c *Channel) Remind(_ context.Context, _ model.Channel, question model.Question, number int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	c.told = append(c.told, fmt.Sprintf("%s %d", question.ID, number))
	return nil
}

// Reminders returns the ids and the numbers given to Remind.
func (c *Channel) Reminders() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.told)
}

func (c *Channel) Receive(context.Context, model.Channel, []model.Question) ([]model.Answer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.answers), c.err
}

func (c *Channel) Close(_ context.Context, _ model.Channel, question model.Question) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	c.closed = append(c.closed, question.ID)
	return nil
}

// Fail lets everything fail, or with nil work again.
func (c *Channel) Fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

// Say answers a question.
func (c *Channel) Say(id, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers = append(c.answers, model.Answer{ID: id, Text: text})
}

// Sent returns the questions given to Send.
func (c *Channel) Sent() []model.Question {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.sent)
}

// Closed returns the ids given to Close.
func (c *Channel) Closed() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.closed)
}

// Ask ends a run with a question.
func (r *Runner) Ask(runID, question string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statuses[runID] = model.RunStatus{State: model.RunExited, Ended: time.Now(), Question: question}
}
