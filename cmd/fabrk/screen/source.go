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

// SourceRow is one source of one directory.
type SourceRow struct {
	model.SourceReport
	Dir     string
	Project string
	State   string
	Until   string // the next poll
	Problem bool   // the state is one
}

func (r SourceRow) key() string { return r.Dir + "\x00" + r.Name }

// From is the driver, or that a command prints the items.
func (r SourceRow) From() string {
	if r.old() {
		return "-"
	}
	return lo.CoalesceOrEmpty(r.Driver, "command")
}

// AsksFor is what the source looks for, as written.
func (r SourceRow) AsksFor() string {
	setting, _ := lo.Find(r.Text, func(setting model.Setting) bool { return setting.Name == "query" || setting.Name == "command" })
	return strings.Join(strings.Fields(setting.Text), " ")
}

func (r SourceRow) old() bool { return r.Every == 0 } // written by a service without these settings

// Sources returns the sources of all directories in the order of the configuration.
func Sources(view app.Overview, now time.Time) []SourceRow {
	return lo.FlatMap(view.Projects, func(project app.ProjectView, _ int) []SourceRow {
		return lo.Map(project.Report.Sources, func(source model.SourceReport, _ int) SourceRow {
			row := SourceRow{SourceReport: source, Dir: project.Dir, Project: project.Name}
			switch {
			case source.Error != "":
				row.State, row.Problem = "failed: "+source.Error, true
			case source.Polled.IsZero():
				row.State = "not polled yet"
			default:
				row.State = "ok, " + clock(source.Polled, now)
			}
			if project.Running && !source.Next.IsZero() {
				row.Until = short(max(0, source.Next.Sub(now)))
			}
			return row
		})
	})
}

// sourceRows lists the sources of all directories.
func (s *Screen) sourceRows() *rows {
	filter := s.filter
	filter.Rule, filter.Type, filter.Source = "", "", "" // they are about items
	sources := lo.Filter(s.feeds, func(source SourceRow, _ int) bool {
		return filter.fits(Row{Dir: source.Dir, Name: source.Name, Type: source.From(), Identity: source.Identity, Rule: strings.Join(source.Rules, " "), Title: source.State, Why: source.AsksFor()})
	})
	return &rows{
		title: s.listTitle("Sources", len(sources)),
		columns: []column{
			{"SOURCE", 6, 24, 0, 0}, {"PROJECT", 6, 20, 4, 4}, {"IDENTITY", 8, 20, 5, 3}, {"FROM", 4, 12, 6, 5}, {"ITEMS", 5, 6, 0, 0}, {"EVERY", 5, 8, 0, 2},
			{"NEXT", 4, 5, 0, 1}, {"STATE", 9, 60, 3, 0}, {"RULES", 6, 40, 2, 6}, {"ASKS FOR", 16, 300, 1, 7},
		},
		cells: lo.Map(sources, func(source SourceRow, _ int) []string {
			return []string{
				source.Name, source.Project, orDash(source.Identity), source.From(), numberOrDash(len(source.ItemIDs)), lo.Ternary(source.old(), "-", long(source.Every)),
				orDash(source.Until), source.State, orDash(strings.Join(source.Rules, ", ")), source.AsksFor(),
			}
		}),
		keys:  lo.Map(sources, func(source SourceRow, _ int) string { return source.key() }),
		color: func(index int) lipgloss.Style { return lo.Ternary(sources[index].Problem, alarm, lipgloss.NewStyle()) },
		enter: func(index int) tea.Cmd {
			s.filter = Filter{Project: sources[index].Dir, Source: sources[index].Name, Waiting: true}
			s.goTo(pageItems)
			return nil
		},
		empty: "no sources, or fabrk did not work here yet",
	}
}

// showSource writes all settings of a source.
func (s *Screen) showSource(text *sheet) (title string) {
	if fresh, ok := lo.Find(s.feeds, func(source SourceRow) bool { return source.key() == s.feed.key() }); ok {
		s.feed = fresh
	}
	source := s.feed
	text.fact("State", lo.Ternary(source.Problem, alarm, lipgloss.NewStyle()).Render(source.State))
	text.fact("Items", strconv.Itoa(len(source.ItemIDs)))
	text.fact("Rules", lo.CoalesceOrEmpty(strings.Join(source.Rules, ", "), "none"))
	if source.old() {
		text.section("The service is older than this screen", "Restart it to see the settings: fabrk stop, then fabrk start")
	} else {
		text.fact("Identity", source.Identity)
		text.fact("Every", long(source.Every))
		text.fact("Next poll", lo.Ternary(source.Until == "", "-", "in "+source.Until))
		for _, setting := range source.Text {
			if !slices.Contains([]string{"identity", "every"}, setting.Name) {
				text.section(strings.ToUpper(setting.Name), setting.Text)
			}
		}
	}
	return fmt.Sprintf("Source(%s/%s)", source.Project, source.Name)
}
