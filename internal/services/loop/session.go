package loop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// session is one Run of the loop. Only its own goroutine touches it, except for results.
type session struct {
	*Loop
	cfg        model.Config
	state      model.State
	active     []model.Run
	identities map[string]model.Identity // rule name; a removed rule keeps its last one
	stops      map[string]time.Time      // run id, last stop
	notes      map[string]model.Note     // run id, the last one that could be read
	locks      map[string]string         // item id, who has it in another configuration
	history    *history
	pruned     time.Time
	later      []model.Request      // that need a poll first
	requests   []model.Request      // taken, but not in the saved state yet
	hurried    map[string]time.Time // rule name, when a person wanted it to run now

	changed  bool            // something happened since the last decision
	decided  time.Time       // the last decision
	next     time.Time       // when the time alone changes it, zero = never
	verdicts []model.Verdict // of it

	channels map[string]*channelState
	errands  chan errandResult

	triggers    map[string]*triggerState
	generation  int
	pollContext context.Context
	cancelPolls context.CancelFunc
	results     chan pollResult
	background  sync.WaitGroup
}

type triggerState struct {
	poll    model.Poll // the last good items, OK says if the last poll worked
	polled  bool
	first   bool // its first items are not in the log yet
	polling bool
	next    time.Time
	asked   time.Time // start of the last poll that ended, also of a failed one
	err     string
}

func (l *Loop) newSession(ctx context.Context, cfg model.Config) (*session, error) {
	state, err := l.state.Load(ctx)
	if err != nil {
		return nil, newSessionError(err)
	}
	active, err := l.unhandledRuns(ctx, state)
	if err != nil {
		return nil, newSessionError(err)
	}
	last, err := l.state.LoadReport(ctx)
	if err != nil {
		l.logger.WarnContext(ctx, "the last report cannot be read, the history may repeat itself", "error", err)
	}
	s := &session{
		Loop: l, state: state, active: active, cancelPolls: func() {},
		identities: map[string]model.Identity{}, stops: map[string]time.Time{}, locks: map[string]string{}, notes: map[string]model.Note{}, hurried: map[string]time.Time{},
		channels: map[string]*channelState{}, errands: make(chan errandResult),
		results: make(chan pollResult), history: newHistory(l, last),
	}
	s.use(ctx, cfg)
	if len(state.Entries)+len(state.Handled)+len(state.LastEnd) == 0 && len(active) > 0 {
		s.recover(ctx)
	}
	return s, nil
}

// recover reads from the run folders what is done, after the state file was deleted. Old failures are forgotten and nothing is reported again.
func (s *session) recover(ctx context.Context) {
	s.logger.WarnContext(ctx, "there is no saved state, finished work is read from the run folders")
	for _, end := range s.endedRuns(ctx) {
		s.active = lo.Reject(s.active, func(run model.Run, _ int) bool { return run.ID == end.run.ID })
		s.state = s.engine.Finish(s.snapshot(), end.run, end.status).State
	}
	for _, entries := range s.state.Entries {
		for id, entry := range entries {
			questions := lo.Filter(entry.Questions, func(question model.Question, _ int) bool { return question.Kind == model.AskedByRun })
			entries[id] = model.Entry{Done: entry.Done, Finished: entry.Finished, Questions: questions}
		}
	}
}

// use takes a configuration and polls everything again. Polls of the old one are dropped.
func (s *session) use(ctx context.Context, cfg model.Config) {
	s.cancelPolls()
	s.pollContext, s.cancelPolls = context.WithCancel(ctx)
	s.cfg, s.changed = cfg, true
	s.generation++
	s.triggers = lo.SliceToMap(cfg.Triggers, func(trigger model.Trigger) (string, *triggerState) { return trigger.Name, &triggerState{} })
	for _, rule := range cfg.Rules {
		s.identities[rule.Name] = rule.Identity
	}
	s.history.configLoaded = now()
	s.history.mistakes = map[string]bool{}
	s.forgetChannels(ctx)
}

func (s *session) reload(ctx context.Context, reload model.Reload) {
	if reload.Err != nil {
		s.history.configError = reload.Err.Error()
		s.logger.ErrorContext(ctx, "the changed configuration has a mistake, the last correct one stays in use", "error", reload.Err)
		return
	}
	s.history.configError = ""
	s.use(ctx, reload.Config)
	s.history.add(ctx, model.Event{Type: model.EventReload})
	s.logger.InfoContext(ctx, "reload", "reason", "the changed configuration is in use")
}

// tick looks at everything once.
func (s *session) tick(ctx context.Context) {
	s.takeResults(ctx)
	s.takeErrands(ctx)
	s.askChannels(ctx)
	ended := s.endedRuns(ctx)
	s.startPolls()

	in := s.snapshot()
	var actions []model.Action
	var events, asks []model.Event
	for _, end := range ended {
		event := endEvent(in.State, end)
		in.Active = lo.Reject(in.Active, func(run model.Run, _ int) bool { return run.ID == end.run.ID })
		decision := s.engine.Finish(in, end.run, end.status)
		in.State = decision.State
		if ask, asked := askEvent(in.State, end.run); asked {
			event.Reason = reasonAsked
			asks = append(asks, ask)
		} else if reason := in.State.Entries[end.run.Rule][end.run.ItemID].NotReady.Reason; reason != "" {
			event.Reason = reasonNotReady + reason
		} else if end.status.Problem != "" && end.status.Code == 0 && event.Reason != reasonDone {
			event.Reason += ", " + end.status.Problem
		}
		events = append(events, event)
		actions = append(actions, decision.Actions...)
		s.pollSoon(end.run.Rule)
	}
	events = append(events, asks...)
	in, retries := s.takeRequests(ctx, in)
	events = append(events, retries...)
	if len(s.hurried) > 0 {
		s.startPolls() // a person waits, so not only at the next tick
	}
	in.Hurry = s.hurry()
	if len(ended)+len(s.requests)+len(in.Hurry) == 0 && !s.isDue(in.Now) {
		s.prune(ctx)
		s.history.report(ctx, s.cfg, s.triggers, s.active, s.explainLocks(s.verdicts), s.extra())
		return
	}
	decision := s.engine.Decide(in)
	in.State = decision.State
	actions = append(actions, decision.Actions...)
	// What was decided can lead to another decision, so only one without any effect is the last.
	changed := len(actions) > 0 || !reflect.DeepEqual(in.State, s.state)

	// Saved first: after a crash in between, the next start decides the same again.
	if err := s.save(ctx, in.State); err != nil {
		s.logger.ErrorContext(ctx, "the state cannot be saved, nothing is started", "error", err)
		s.changed = true
		return
	}
	s.changed, s.decided, s.next, s.verdicts = changed, in.Now, decision.Next, decision.Verdicts
	s.active, s.requests, s.later = in.Active, s.later, nil
	for index, event := range events {
		s.history.add(ctx, event)
		if index < len(ended) {
			s.history.tellEnd(ctx, event, ended[index])
			s.forgetNote(ctx, ended[index])
			continue
		}
		s.history.tell(ctx, wishes[event.Type], cmp.Or(event.Name, event.Item), event.Rule, firstWords(event.Reason))
	}
	s.history.tellFirst(ctx, s.cfg, s.triggers, decision.Verdicts)
	for _, end := range ended {
		if end.status.State == model.RunLost && end.run.Stop != "" {
			s.stopRun(ctx, end.run) // its session may still be open
		}
	}
	before := s.running()
	for _, action := range actions {
		s.carryOut(ctx, action)
	}
	s.tellHurried(ctx, in.Hurry, before, decision.Verdicts)
	s.prune(ctx)
	s.history.report(ctx, s.cfg, s.triggers, s.active, s.explainLocks(decision.Verdicts), s.extra())
}

// isDue says if a new decision can differ from the last one. Without it, every item would be read again for every rule at each tick.
func (s *session) isDue(at time.Time) bool {
	clockWentBack := at.Before(s.decided)
	return s.changed || clockWentBack || !s.next.IsZero() && !at.Before(s.next)
}

// takeRequests frees the items that a person wants to start again, takes the answers, and notes the rules that shall run now.
func (s *session) takeRequests(ctx context.Context, in model.Snapshot) (model.Snapshot, []model.Event) {
	requests, err := s.Loop.state.TakeRequests(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "the requests cannot be read", "error", err)
	}
	s.requests = append(s.requests, requests...)
	var events []model.Event
	s.later = nil
	for _, request := range s.requests {
		if request.Act != "" {
			state, happened := s.act(in, request)
			in.State, events = state, append(events, happened...)
			continue
		}
		if request.Question != "" {
			state, answered := s.answer(in, model.Answer{ID: request.Question, Text: request.Answer})
			in.State, events = state, append(events, answered...)
			continue
		}
		if request.Trigger != "" {
			if trigger := s.triggers[request.Trigger]; trigger != nil {
				trigger.next = time.Time{}
			}
			continue
		}
		if request.ItemID == "" {
			s.hurried[request.Rule] = now()
			s.pollSoon(request.Rule)
			continue
		}
		before := in.State.Entries[request.Rule][request.ItemID]
		in.State = s.engine.Retry(in, request).State
		after := in.State.Entries[request.Rule][request.ItemID]
		freed, forced := before.Stuck != "" && after.Stuck == "", after.Forced && !before.Forced
		if !freed && !forced {
			continue
		}
		events = append(events, model.Event{
			Type: model.EventRetry, Rule: request.Rule, Identity: s.identities[request.Rule].Name,
			Item: request.ItemID, Name: s.history.names[request.ItemID], Key: before.Key,
			Reason: strings.TrimSpace(lo.Ternary(forced, "a person starts it in any state", "") + lo.Ternary(request.Note == "", "", " with the note: "+request.Note)),
		})
		s.pollSoon(request.Rule)
	}
	return in, events
}

func (s *session) snapshot() model.Snapshot {
	polls := map[string]model.Poll{}
	for name, trigger := range s.triggers {
		if trigger.polled {
			polls[name] = trigger.poll
		}
	}
	return model.Snapshot{Config: s.cfg, Polls: polls, Active: s.active, State: s.state, Now: now()}
}

func (s *session) save(ctx context.Context, state model.State) error {
	if reflect.DeepEqual(state, s.state) {
		return nil
	}
	if err := s.Loop.state.Save(ctx, state); err != nil {
		return err
	}
	s.state = state
	return nil
}

func (s *session) startPolls() {
	for _, trigger := range s.cfg.Triggers {
		current := s.triggers[trigger.Name]
		if current.polling || now().Before(current.next) {
			continue
		}
		current.polling = true
		current.next = now().Add(trigger.Every)
		ctx, generation := s.pollContext, s.generation
		s.background.Go(func() {
			result := s.poll(ctx, trigger)
			result.generation = generation
			select {
			case s.results <- result:
			case <-ctx.Done():
			}
		})
	}
}

func (s *session) takeResults(ctx context.Context) {
	for {
		select {
		case result := <-s.results:
			if result.generation == s.generation {
				s.takeResult(ctx, result)
			}
		default:
			return
		}
	}
}

func (s *session) takeResult(ctx context.Context, result pollResult) {
	s.changed = true
	current := s.triggers[result.trigger]
	current.polling, current.asked = false, result.started
	if result.err != nil {
		if current.err != result.err.Error() {
			s.logger.ErrorContext(ctx, "a poll failed", "trigger", result.trigger, "error", result.err)
		}
		current.err = result.err.Error()
		current.poll.OK = false
		return
	}
	if current.err != "" {
		s.logger.InfoContext(ctx, "polls work again", "trigger", result.trigger)
	}
	current.err = ""
	current.first = !current.polled
	current.polled = true
	current.poll = model.Poll{Started: result.started, OK: true, Items: result.items}
	s.history.items(ctx, result.trigger, result.items, !current.first)
}

// pollSoon: what a run changed is only visible in a new poll.
func (s *session) pollSoon(ruleName string) {
	rule, found := lo.Find(s.cfg.Rules, func(rule model.Rule) bool { return rule.Name == ruleName })
	if trigger := s.triggers[rule.Trigger]; found && trigger != nil {
		trigger.next = time.Time{}
	}
}

type ending struct {
	run    model.Run
	status model.RunStatus
}

func (s *session) endedRuns(ctx context.Context) []ending {
	var ended []ending
	for _, run := range s.active {
		status, err := s.runner.Status(ctx, run)
		if err != nil {
			s.logger.ErrorContext(ctx, "the status of a run cannot be read", "run", run.ID, "error", err)
			continue
		}
		if status.Note != nil {
			s.notes[run.ID] = *status.Note
		} else if last, known := s.notes[run.ID]; known {
			status.Note = &last
		}
		if status.State != model.RunRunning {
			ended = append(ended, ending{run: run, status: s.withResult(ctx, run, status)})
		}
	}
	return ended
}

// extra is the part of the report that comes from the state.
func (s *session) extra() model.Report {
	rules := lo.Map(s.cfg.Rules, func(rule model.Rule, _ int) model.RuleReport {
		return model.RuleReport{Name: rule.Name, Usage: s.usage(rule.MaxUsage, rule.Name)}
	})
	return model.Report{Rules: rules, Questions: s.questionReports(), Progress: s.progress(), Skipped: s.skipReports(), Paused: s.state.Paused, Usage: s.usage(s.cfg.MaxUsage, "")}
}

// usage sums up the last 24 hours of a rule, or of all.
func (s *session) usage(limit float64, rule string) model.UsageReport {
	report := model.UsageReport{Max: limit}
	oldest := now().Add(-24 * time.Hour)
	for _, spent := range s.state.Usage {
		if (rule == "" || spent.Rule == rule) && spent.At.After(oldest) {
			report.Used += spent.Amount
			report.Runs++
			report.Guessed += lo.Ternary(spent.Guess, 1, 0)
		}
	}
	return report
}

// progress is what the running commands say, by the id of the run.
func (s *session) progress() map[string]string {
	texts := map[string]string{}
	for _, run := range s.active {
		if text := s.notes[run.ID].Progress; text != "" {
			texts[run.ID] = firstWords(text)
		}
	}
	return texts
}

// forgetNote is for a run whose end is counted.
func (s *session) forgetNote(ctx context.Context, end ending) {
	if end.status.NoteProblem != "" {
		s.logger.WarnContext(ctx, "the file FABRK_STATUS of a run cannot be read", "run", end.run.ID, "error", end.status.NoteProblem)
	}
	delete(s.notes, end.run.ID)
}

// withResult reads what a run printed when a rule uses it, or when its own rule says what must be in it.
func (s *session) withResult(ctx context.Context, run model.Run, status model.RunStatus) model.RunStatus {
	rule, _ := lo.Find(s.cfg.Rules, func(rule model.Rule) bool { return rule.Name == run.Rule })
	if !rule.Results && len(rule.Fields) == 0 || status.State != model.RunExited {
		return status
	}
	var err error
	if status.Result, err = s.runner.Result(ctx, run.ID); err != nil {
		status.Problem = "its result cannot be used: " + err.Error()
	}
	if err == nil {
		status.Problem = missingFields(rule.Fields, status.Result)
	}
	if status.Problem != "" || !rule.Results {
		status.Result = nil
	}
	return status
}

// missingFields says what is wrong with a result, or nothing.
func missingFields(fields []string, result json.RawMessage) string {
	if len(fields) == 0 {
		return ""
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(result, &object); err != nil || object == nil {
		return "its result is not a JSON object with " + strings.Join(fields, ", ")
	}
	missing := lo.Reject(fields, func(field string, _ int) bool { _, there := object[field]; return there })
	if len(missing) == 0 {
		return ""
	}
	return "its result has no " + strings.Join(missing, ", ")
}

const (
	reasonDone  = "done_when is true"
	reasonAsked = "asked a question"

	reasonNotReady = "not ready: "
	reasonSkipped  = "skipped"
)

// wishes are the words of the log for what is not the end of a run.
var wishes = map[model.EventType]string{
	model.EventAsk: "asks", model.EventAnswer: "answered", model.EventRetry: "retry",
	model.EventDone: "done", model.EventSkip: "skip", model.EventUnskip: "unskip", model.EventPause: "pause", model.EventResume: "resume",
}

func endEvent(state model.State, end ending) model.Event {
	entry := state.Entries[end.run.Rule][end.run.ItemID]
	_, skipped := state.Skipped[end.run.ItemID]
	reason := fmt.Sprintf("exit %d", end.status.Code)
	switch {
	case !entry.DoneAt.IsZero():
		reason = reasonDone
	case entry.TimedOut:
		reason = "timeout"
	case skipped && (end.status.State != model.RunExited || end.status.Code != 0):
		reason = reasonSkipped
	case end.status.State == model.RunLost:
		reason = "killed"
	}
	run := end.run
	return model.Event{Type: model.EventEnd, Rule: run.Rule, Identity: run.Identity, Item: run.ItemID, Name: run.ItemName, Key: run.Key, RunID: run.ID, Reason: reason}
}

func (s *session) carryOut(ctx context.Context, action model.Action) {
	switch action.Kind {
	case model.ActionStart:
		s.start(ctx, action)
	case model.ActionStop:
		s.stop(ctx, action)
	case model.ActionStuck:
		s.stuck(ctx, action)
	case model.ActionAsk:
		s.ask(ctx, action)
	}
}

func (s *session) start(ctx context.Context, action model.Action) {
	delete(s.locks, action.Item.ID)
	run, err := newRun(action)
	if err == nil {
		err = s.runner.Start(ctx, run, action.Rule.Identity)
	}
	if err == nil {
		s.active = append(s.active, run)
		s.history.add(ctx, model.Event{
			Type: model.EventStart, Rule: run.Rule, Identity: run.Identity, Item: run.ItemID, Name: run.ItemName, Key: run.Key, RunID: run.ID,
			Reason: "run " + run.ID + " as " + run.Identity,
		})
		s.history.tell(ctx, "start", run.Label(), run.Rule, "as "+run.Identity+", run "+run.ID)
		return
	}
	if errors.Is(err, core.ErrLocked) {
		s.locks[action.Item.ID] = err.Error()
		state := s.state.Clone()
		state.LastEnd[action.Item.ID] = now() // look again after the next poll
		if entry, known := state.Entries[action.Rule.Name][action.Item.ID]; known && action.Forced {
			entry.Forced = true // the wish waits for the lock too
			state.Entries[action.Rule.Name][action.Item.ID] = entry
		}
		s.keep(ctx, state)
		return
	}
	final := errors.Is(err, core.ErrUnsafeValue) || errors.Is(err, core.ErrItemTooLarge)
	decision := s.engine.StartFailed(s.snapshot(), action, err.Error(), final)
	s.logger.WarnContext(ctx, "a run could not start", "rule", action.Rule.Name, "item", action.Item.Label(), "error", err)
	s.keep(ctx, decision.State)
	for _, next := range decision.Actions {
		s.carryOut(ctx, next)
	}
}

// keep uses the state even when it cannot be saved, so a failed start is not tried again at once.
func (s *session) keep(ctx context.Context, state model.State) {
	if err := s.save(ctx, state); err != nil {
		s.logger.ErrorContext(ctx, "the state cannot be saved", "error", err)
		s.state = state
	}
}

func newRun(action model.Action) (model.Run, error) {
	rule := action.Rule
	run := model.Run{
		ID: model.NewRunID(), Rule: rule.Name, Identity: rule.Identity.Name, ItemID: action.Item.ID, ItemName: action.Item.Name, ItemType: action.Item.Type, Key: action.Key,
		Interactive: rule.Interactive, Timeout: rule.Timeout, Started: now(), Item: action.Item.Raw, Runs: action.Item.Runs, Said: action.Said, Session: action.Session, Forced: action.Forced,
	}
	for _, text := range []struct {
		name     string
		template model.Template
		target   *string
	}{{"run", rule.Run, &run.Command}, {"workdir", rule.Workdir, &run.Workdir}, {"stop", rule.Stop, &run.Stop}} {
		if text.template == nil {
			continue
		}
		var err error
		if *text.target, err = text.template.Render(action.Item, run.ID); err != nil {
			return model.Run{}, fmt.Errorf("%s: %w", text.name, err)
		}
	}
	return run, nil
}

func (s *session) stop(ctx context.Context, action model.Action) {
	run, found := lo.Find(s.active, func(run model.Run) bool { return run.ID == action.RunID })
	if !found || now().Before(s.stops[run.ID].Add(stopAgainAfter)) {
		return
	}
	s.stopRun(ctx, run)
}

func (s *session) stopRun(ctx context.Context, run model.Run) {
	s.stops[run.ID] = now()
	identity := s.identities[run.Rule]
	s.background.Go(func() {
		if err := s.runner.Stop(ctx, run, identity); err != nil && ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "a run could not be stopped", "run", run.ID, "error", err)
		}
	})
}

func (s *session) stuck(ctx context.Context, action model.Action) {
	s.history.add(ctx, model.Event{
		Type: model.EventStuck, Rule: action.Rule.Name, Identity: action.Rule.Identity.Name, Item: action.Item.ID, Name: action.Item.Name, Key: action.Key, Reason: action.Reason,
	})
	s.history.tell(ctx, "stuck", action.Item.Label(), action.Rule.Name, action.Reason)
}

func (s *session) ask(ctx context.Context, action model.Action) {
	s.history.add(ctx, model.Event{Type: model.EventAsk, Rule: action.Rule.Name, Item: action.Item.ID, Name: action.Item.Name, Key: action.Key, Reason: action.Reason})
	s.history.tell(ctx, wishes[model.EventAsk], action.Item.Label(), action.Rule.Name, firstWords(action.Reason))
}

// tried are the states of an item whose start was just refused.
var tried = []model.VerdictState{model.VerdictPoll, model.VerdictStart, model.VerdictRunning}

// explainLocks names who has an item that another configuration works on. A locked item has no run here.
func (s *session) explainLocks(verdicts []model.Verdict) []model.Verdict {
	return lo.Map(verdicts, func(verdict model.Verdict, _ int) model.Verdict {
		holder, locked := s.locks[verdict.ItemID]
		if locked && slices.Contains(tried, verdict.State) {
			verdict.State, verdict.Why = model.VerdictWaits, holder
		}
		return verdict
	})
}

func (s *session) prune(ctx context.Context) {
	if now().Before(s.pruned.Add(pruneEvery)) {
		return
	}
	s.pruned = now()
	removed, err := s.runner.Prune(ctx, now().Add(-s.Loop.cfg.KeepRuns))
	if err != nil {
		s.logger.ErrorContext(ctx, "old runs cannot be removed", "error", err)
	}
	if len(removed) == 0 {
		return
	}
	state := s.state.Clone()
	for _, id := range removed {
		delete(state.Handled, id)
	}
	s.keep(ctx, state)
}
