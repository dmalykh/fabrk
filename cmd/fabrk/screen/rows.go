// Package screen shows all items of all added directories in the terminal.
package screen

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const silence = 30 * time.Second // the loop saves its report more often

// State is what happens with an item. An item has the first one that one of its rules has.
type State int

const (
	Running State = iota
	Stuck
	Mistake
	NeedsYou // a run or a rule asks something
	Queued
	Settling
	Waiting
	Skipped // by a person
	Done
)

func (s State) String() string {
	return [...]string{"running", "stuck", "mistake", "needs you", "queued", "settling", "waiting", "skipped", "done"}[s]
}

// Row is one item with the rule that matters most.
type Row struct {
	Dir      string
	Project  string
	ItemID   string // only to find it again, never shown
	Parent   string // the ItemID of the one above it, or empty
	Name     string
	Type     string // for example pr or issue
	Title    string
	Finished string // the rules that did their work
	Rule     string
	Trigger  string // of the rule
	Identity string
	RunID    string
	Why      string
	State    State
	Since    time.Duration // of a run
	onlyAsks bool          // its rule has no command
	away     int           // how far its rule is from starting
}

func (r Row) key() string { return r.Dir + "\x00" + r.ItemID }

func byKey(rows []Row) map[string]Row { return lo.KeyBy(rows, Row.key) }

// StateText is the state for people.
func (r Row) StateText() string {
	if r.State == Running {
		return "running " + short(r.Since)
	}
	return r.State.String()
}

// Filter says which rows are shown. Empty fields fit everything.
type Filter struct {
	Project  string // its directory
	Identity string
	Rule     string // then an item is shown as this rule sees it
	Trigger  string
	Type     string
	Text     string
	Waiting  bool // also items that wait or are done
}

func (f Filter) fits(row Row) bool {
	text := strings.ToLower(strings.Join([]string{row.Name, row.Type, row.Title, row.Rule, row.Identity, row.Why}, "\n"))
	fits := func(wanted, value string) bool { return wanted == "" || wanted == value }
	return fits(f.Project, row.Dir) && fits(f.Identity, row.Identity) && fits(f.Rule, row.Rule) && fits(f.Trigger, row.Trigger) && fits(f.Type, row.Type) && strings.Contains(text, strings.ToLower(f.Text))
}

// Rows returns the items that fit, and counts all of them, also the hidden ones that wait.
func Rows(view app.Overview, filter Filter, now time.Time) (rows []Row, counts map[State]int) {
	return pick(allRows(view, filter.Rule, now), filter)
}

// allRows shows each item once. With a rule it has only the items of this rule, as the rule sees them.
func allRows(view app.Overview, rule string, now time.Time) []Row {
	rows := lo.FlatMap(view.Projects, func(project app.ProjectView, _ int) []Row { return projectRows(project, rule, now) })
	slices.SortStableFunc(rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.State, b.State), cmp.Compare(a.away, b.away), natural(a.Project, b.Project), natural(a.Name, b.Name))
	})
	return rows
}

func pick(all []Row, filter Filter) (rows []Row, counts map[State]int) {
	rows, counts = []Row{}, map[State]int{}
	for _, row := range all {
		if !filter.fits(row) {
			continue
		}
		counts[row.State]++
		if filter.Waiting || row.State < Waiting {
			rows = append(rows, row)
		}
	}
	return rows, counts
}

func projectRows(project app.ProjectView, only string, now time.Time) []Row {
	report := project.Report
	if only != "" {
		report.Active = lo.Filter(report.Active, func(run model.Run, _ int) bool { return run.Rule == only })
		report.Verdicts = lo.Filter(report.Verdicts, func(verdict model.Verdict, _ int) bool { return verdict.Rule == only })
	}
	rules := lo.KeyBy(report.Rules, func(rule model.RuleReport) string { return rule.Name })
	events := lo.GroupBy(project.Events, func(event model.Event) string { return event.Item })
	verdicts := lo.GroupBy(report.Verdicts, func(verdict model.Verdict) string { return verdict.ItemID })
	var rows []Row
	add := func(row Row) {
		row.Dir, row.Project, row.Title, row.Type = project.Dir, project.Name, report.Titles[row.ItemID], report.Types[row.ItemID]
		row.Parent = report.Parents[row.ItemID]
		row.Trigger, row.onlyAsks = rules[row.Rule].Trigger, rules[row.Rule].OnlyAsks
		row.Finished = finished(events[row.ItemID], rules[row.Rule], row)
		rows = append(rows, row)
	}

	running := map[string]bool{}
	for _, run := range report.Active {
		if running[run.ItemID] {
			continue // another entry of the same for_each, it is in the line of the first one
		}
		running[run.ItemID] = true
		others := lo.FilterMap(report.Active, func(other model.Run, _ int) (string, bool) {
			return other.Rule, other.ItemID == run.ItemID && other.ID != run.ID && !project.Ended[other.ID]
		})
		if project.Ended[run.ID] {
			add(Row{ItemID: run.ItemID, Name: run.Label(), Rule: run.Rule, Identity: run.Identity, RunID: run.ID, Why: "its command ended, the next start counts it", State: Queued})
			continue
		}
		why := "as " + run.Identity
		if len(others) > 0 {
			why += ", with " + strings.Join(others, ", ")
		}
		if text := report.Progress[run.ID]; text != "" {
			why += ": " + text
		}
		if !project.Running {
			why += ", last seen " + clock(report.Time, now)
		}
		add(Row{ItemID: run.ItemID, Name: run.Label(), Rule: run.Rule, Identity: run.Identity, RunID: run.ID, Why: why, State: Running, Since: now.Sub(run.Started)})
	}
	for _, id := range lo.Uniq(lo.Map(report.Verdicts, func(verdict model.Verdict, _ int) string { return verdict.ItemID })) {
		if running[id] {
			continue
		}
		main := slices.MinFunc(verdicts[id], func(a, b model.Verdict) int {
			return cmp.Or(cmp.Compare(stateOf(a), stateOf(b)), cmp.Compare(distance(a), distance(b)))
		})
		state := stateOf(main)
		if only != "" && state == Running {
			state = Waiting // for the run of another rule
		}
		away := lo.Ternary(state == Waiting, distance(main), 0)
		add(Row{ItemID: id, Name: main.Label(), Rule: main.Rule, Identity: rules[main.Rule].Identity, Why: why(main), State: state, away: away})
	}
	return rows
}

func stateOf(verdict model.Verdict) State {
	switch verdict.State {
	case model.VerdictSettling:
		return Settling
	case model.VerdictRunning:
		return Running
	case model.VerdictStuck:
		return Stuck
	case model.VerdictError:
		return Mistake
	case model.VerdictAsks:
		return NeedsYou
	case model.VerdictStart, model.VerdictRetry, model.VerdictLimit, model.VerdictPaused, model.VerdictUsage:
		return Queued
	case model.VerdictDone:
		return Done
	case model.VerdictSkipped:
		return Skipped
	default:
		return Waiting
	}
}

// distance says how far a rule is from wanting its item. One with a true condition is always closer than one without.
func distance(verdict model.Verdict) int {
	if verdict.State == model.VerdictNoMatch {
		return 1000 + len(verdict.Missing)
	}
	return len(verdict.Missing)
}

func why(verdict model.Verdict) string {
	if reason, queued := verdict.Queued(); queued {
		return reason
	}
	switch {
	case verdict.State == model.VerdictStart:
		return "starts now"
	case verdict.State == model.VerdictAsks:
		return "asks: " + verdict.Why
	case len(verdict.Missing) > 1:
		return fmt.Sprintf("%s  +%d more", needs(verdict.Missing[0]), len(verdict.Missing)-1)
	case len(verdict.Missing) == 1:
		return needs(verdict.Missing[0])
	default:
		return verdict.Why
	}
}

// restart is what the key r does with an item.
type restart struct {
	rules    []string
	force    bool   // they start whatever their conditions say, otherwise they gave up and only try again
	question string // to answer first, because fabrk itself would not start it
	refusal  string // then nothing happens
}

func restartOf(row Row, verdicts []model.Verdict) restart {
	verdicts = lo.Filter(verdicts, func(verdict model.Verdict, _ int) bool { return verdict.ItemID == row.ItemID })
	rules := func(wanted func(model.Verdict) bool) []string {
		return lo.FilterMap(verdicts, func(verdict model.Verdict, _ int) (string, bool) { return verdict.Rule, wanted(verdict) })
	}
	if stuck := rules(func(verdict model.Verdict) bool { return verdict.State == model.VerdictStuck }); len(stuck) > 0 && row.State <= Stuck {
		return restart{rules: stuck}
	}
	if row.onlyAsks {
		return restart{refusal: row.Rule + " only asks, there is nothing to start" + lo.Ternary(row.State == NeedsYou, ": a answers", "")}
	}
	main, found := lo.Find(verdicts, func(verdict model.Verdict) bool { return verdict.Rule == row.Rule })
	switch {
	case row.State == Skipped:
		return restart{refusal: row.Name + " is skipped, take it back first"}
	case row.State == Running, main.State == model.VerdictRunning:
		return restart{refusal: row.Name + " runs now, there is nothing to restart"}
	case !found, main.State == model.VerdictStart, main.State == model.VerdictLimit, main.State == model.VerdictPaused, main.State == model.VerdictUsage:
		return restart{refusal: row.Name + " starts by itself: " + row.Why}
	}
	// The other entries of its for_each may run at the same time.
	wish := restart{force: true, rules: rules(func(verdict model.Verdict) bool {
		return verdict.State == main.State && model.SameGroup(verdict.Rule, main.Rule)
	})}
	if row.State != Queued && row.State != Settling {
		wish.question = "Start " + strings.Join(wish.rules, ", ") + " for " + row.Name + " anyway? y/n   " + why(main)
	}
	return wish
}

// needs says a false condition as a sentence.
func needs(part string) string {
	condition, values := splitPart(part)
	if values == "" {
		return "needs " + condition
	}
	return "needs " + condition + ", now " + values
}

// splitPart divides a part of a condition as model.Part has it: the text, and the current values in brackets.
func splitPart(part string) (condition, values string) {
	condition, values, _ = strings.Cut(part, "   [")
	return condition, strings.TrimSuffix(values, "]")
}

const (
	reasonExit = "exit 0"
	reasonDone = "done_when is true"
)

// finished lists the rules that did their work on an item.
func finished(events []model.Event, current model.RuleReport, row Row) string {
	var steps []string
	for _, event := range events {
		// A command with done_when that ended by itself did not finish its work when its rule is still the current one.
		worked := event.Reason == reasonDone || event.Reason == reasonExit && (!current.DoneWhen || event.Rule != current.Name || row.State == Done)
		if event.Type == model.EventEnd && worked {
			steps = append(steps, event.Rule+" ✓")
		}
	}
	return strings.Join(lo.Uniq(steps), " → ")
}

// RuleRow is one rule of one directory.
type RuleRow struct {
	model.RuleReport
	Dir     string
	Project string
	Counts  map[State]int // of its items
	Total   int
	False   map[string]int // part of when, items for which it is false
}

func (r RuleRow) key() string { return r.Dir + "\x00" + r.Name }

// Limit is how many commands run and how many may.
func (r RuleRow) Limit() string {
	if r.MaxParallel == 0 {
		return strconv.Itoa(r.Counts[Running])
	}
	return fmt.Sprintf("%d/%d", r.Counts[Running], r.MaxParallel)
}

// Rules returns the rules of all directories in the order of the configuration.
func Rules(view app.Overview, now time.Time) []RuleRow {
	return lo.FlatMap(view.Projects, func(project app.ProjectView, _ int) []RuleRow {
		return lo.Map(project.Report.Rules, func(rule model.RuleReport, _ int) RuleRow {
			counts := lo.CountValuesBy(projectRows(project, rule.Name, now), func(row Row) State { return row.State })
			row := RuleRow{RuleReport: rule, Dir: project.Dir, Project: project.Name, Counts: counts, False: map[string]int{}}
			for _, verdict := range project.Report.Verdicts {
				if verdict.Rule != rule.Name {
					continue
				}
				row.Total++
				for _, part := range verdict.Missing {
					text, _ := splitPart(part)
					row.False[text]++
				}
			}
			return row
		})
	})
}

// ProjectRow is one added directory.
type ProjectRow struct {
	Dir       string
	Name      string
	State     string
	Problem   bool // the state is one
	Runs      string
	NextPoll  string
	LastEvent string
	Items     int
	Queued    int
	Settling  int
	Stuck     int
}

// Projects returns all directories in the order they were added.
func Projects(view app.Overview, now time.Time) []ProjectRow {
	return lo.Map(view.Projects, func(project app.ProjectView, _ int) ProjectRow {
		report := project.Report
		row := ProjectRow{Dir: project.Dir, Name: project.Name}
		row.State, row.Problem = projectState(project, now)
		if row.Problem {
			row.State = "problem: " + row.State // the marked row has no color
		}
		if report.Time.IsZero() {
			return row
		}
		_, counts := Rows(app.Overview{Projects: []app.ProjectView{project}}, Filter{}, now)
		row.Queued, row.Settling, row.Stuck = counts[Queued], counts[Settling], counts[Stuck]
		row.Runs = fmt.Sprintf("%d/%d", lo.CountBy(report.Active, func(run model.Run) bool { return !run.Interactive && !project.Ended[run.ID] }), report.MaxParallel)
		row.Items = len(lo.Uniq(lo.FlatMap(report.Triggers, func(trigger model.TriggerReport, _ int) []string { return trigger.ItemIDs })))
		if project.Running && len(report.Triggers) > 0 {
			next := slices.MinFunc(report.Triggers, func(a, b model.TriggerReport) int { return a.Next.Compare(b.Next) }).Next
			row.NextPoll = lo.Ternary(isSilent(project, now), "late", short(max(0, next.Sub(now))))
		}
		if last, ok := lo.Last(project.Events); ok {
			row.LastEvent = strings.TrimSpace(clock(last.Time, now) + " " + string(last.Type) + " " + last.Label())
		}
		return row
	})
}

// isSilent says if the service runs, but its loop for this project gives no sign of life.
func isSilent(project app.ProjectView, now time.Time) bool {
	return project.Running && now.Sub(project.Report.Time) > silence
}

func projectState(project app.ProjectView, now time.Time) (text string, problem bool) {
	report := project.Report
	failed, anyFailed := lo.Find(report.Triggers, func(trigger model.TriggerReport) bool { return trigger.Error != "" })
	switch {
	case project.Err != nil:
		return project.Err.Error(), true
	case project.Running && report.ConfigError != "":
		return "configuration error: " + report.ConfigError, true
	case project.Problem != "":
		return project.Problem, true
	case report.Time.IsZero():
		return "has not run yet", false
	case project.Running && !report.Paused.IsZero():
		return "paused since " + clock(report.Paused, now), false
	case !project.Running:
		return "not running, last seen " + clock(report.Time, now), false
	case isSilent(project, now):
		return "silent since " + clock(report.Time, now) + ", nothing is polled or started", true
	case anyFailed:
		return "last poll of " + failed.Name + " failed: " + failed.Error, true
	default:
		return "running since " + clock(report.Started, now), false
	}
}

var digits = regexp.MustCompile(`\d+|\D+`)

// natural compares numbers in texts as numbers: ui#9 comes before ui#48.
func natural(a, b string) int {
	left, right := digits.FindAllString(a, -1), digits.FindAllString(b, -1)
	return slices.CompareFunc(left, right, func(a, b string) int {
		first, err := strconv.ParseUint(a, 10, 64)
		second, otherErr := strconv.ParseUint(b, 10, 64)
		if err == nil && otherErr == nil {
			return cmp.Compare(first, second)
		}
		return cmp.Compare(a, b)
	})
}

// short is a duration without small parts: 40s, 12m, 3h, 2d.
func short(duration time.Duration) string {
	switch {
	case duration < time.Minute:
		return fmt.Sprintf("%ds", int(max(0, duration).Seconds()))
	case duration < time.Hour:
		return fmt.Sprintf("%dm", int(duration.Minutes()))
	case duration < 48*time.Hour:
		return fmt.Sprintf("%dh", int(duration.Hours()))
	default:
		return fmt.Sprintf("%dd", int(duration.Hours()/24))
	}
}

// clock is the time of a day, with the date when it is not today.
func clock(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("2 Jan 15:04")
}
