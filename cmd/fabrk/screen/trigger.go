package screen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// TriggerRow is one trigger of one directory.
type TriggerRow struct {
	model.TriggerReport
	Dir     string
	Project string
	State   string
	Until   string // the next poll
	Problem bool   // the state is one
}

func (r TriggerRow) key() string { return r.Dir + "\x00" + r.Name }

// From is the driver, or that a command prints the items.
func (r TriggerRow) From() string {
	if r.old() {
		return "-"
	}
	return lo.CoalesceOrEmpty(r.Driver, "command")
}

// AsksFor is what the trigger looks for, as written.
func (r TriggerRow) AsksFor() string {
	setting, _ := lo.Find(r.Text, func(setting model.Setting) bool { return setting.Name == "query" || setting.Name == "command" })
	return strings.Join(strings.Fields(setting.Text), " ")
}

func (r TriggerRow) old() bool { return r.Every == 0 } // written by a service without these settings

// Triggers returns the triggers of all directories in the order of the configuration.
func Triggers(view app.Overview, now time.Time) []TriggerRow {
	return lo.FlatMap(view.Projects, func(project app.ProjectView, _ int) []TriggerRow {
		return lo.Map(project.Report.Triggers, func(trigger model.TriggerReport, _ int) TriggerRow {
			row := TriggerRow{TriggerReport: trigger, Dir: project.Dir, Project: project.Name}
			switch {
			case trigger.Error != "":
				row.State, row.Problem = "failed: "+trigger.Error, true
			case trigger.Polled.IsZero():
				row.State = "not polled yet"
			default:
				row.State = "ok, " + clock(trigger.Polled, now)
			}
			if project.Running && !trigger.Next.IsZero() {
				row.Until = short(max(0, trigger.Next.Sub(now)))
			}
			return row
		})
	})
}

// triggerRows lists the triggers of all directories.
func (s *Screen) triggerRows() *rows {
	filter := s.filter
	filter.Rule, filter.Type, filter.Trigger = "", "", "" // they are about items
	triggers := lo.Filter(s.feeds, func(trigger TriggerRow, _ int) bool {
		return filter.fits(Row{Dir: trigger.Dir, Name: trigger.Name, Type: trigger.From(), Identity: trigger.Identity, Rule: strings.Join(trigger.Rules, " "), Title: trigger.State, Why: trigger.AsksFor()})
	})
	return &rows{
		title: s.listTitle("Triggers", len(triggers)),
		columns: []column{
			{"TRIGGER", 6, 24, 0, 0}, {"PROJECT", 6, 20, 4, 4}, {"IDENTITY", 8, 20, 5, 3}, {"FROM", 4, 12, 6, 5}, {"ITEMS", 5, 6, 0, 0}, {"EVERY", 5, 8, 0, 2},
			{"NEXT", 4, 5, 0, 1}, {"STATE", 9, 60, 3, 0}, {"RULES", 6, 40, 2, 6}, {"ASKS FOR", 16, 300, 1, 7},
		},
		cells: lo.Map(triggers, func(trigger TriggerRow, _ int) []string {
			return []string{
				trigger.Name, trigger.Project, orDash(trigger.Identity), trigger.From(), numberOrDash(len(trigger.ItemIDs)), lo.Ternary(trigger.old(), "-", long(trigger.Every)),
				orDash(trigger.Until), trigger.State, orDash(strings.Join(trigger.Rules, ", ")), trigger.AsksFor(),
			}
		}),
		keys:  lo.Map(triggers, func(trigger TriggerRow, _ int) string { return trigger.key() }),
		color: func(index int) lipgloss.Style { return lo.Ternary(triggers[index].Problem, alarm, lipgloss.NewStyle()) },
		enter: func(index int) tea.Cmd {
			s.filter = Filter{Project: triggers[index].Dir, Trigger: triggers[index].Name, Waiting: true}
			s.goTo(pageItems)
			return nil
		},
		empty: "no triggers, or fabrk did not work here yet",
	}
}

// showTrigger writes all settings of a trigger.
func (s *Screen) showTrigger(text *sheet) (title string) {
	if fresh, ok := lo.Find(s.feeds, func(trigger TriggerRow) bool { return trigger.key() == s.feed.key() }); ok {
		s.feed = fresh
	}
	trigger := s.feed
	text.fact("State", lo.Ternary(trigger.Problem, alarm, lipgloss.NewStyle()).Render(trigger.State))
	text.fact("Items", strconv.Itoa(len(trigger.ItemIDs)))
	text.fact("Rules", lo.CoalesceOrEmpty(strings.Join(trigger.Rules, ", "), "none"))
	if trigger.old() {
		text.section("The service is older than this screen", "Restart it to see the settings: fabrk stop, then fabrk start")
	} else {
		text.fact("Identity", trigger.Identity)
		text.fact("Every", long(trigger.Every))
		text.fact("Next poll", lo.Ternary(trigger.Until == "", "-", "in "+trigger.Until))
		for _, setting := range trigger.Text {
			if !slices.Contains([]string{"identity", "every"}, setting.Name) {
				text.section(strings.ToUpper(setting.Name), setting.Text)
			}
		}
	}
	return fmt.Sprintf("Trigger(%s/%s)", trigger.Project, trigger.Name)
}
