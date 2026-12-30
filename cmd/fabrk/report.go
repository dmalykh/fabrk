package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const reportSince = 24 * time.Hour

// summary is what fabrk report --json prints. docs/configuration.md has an example.
type summary struct {
	Since    time.Time        `json:"since"`
	Running  bool             `json:"running"`
	Projects []projectSummary `json:"projects"`
}

type projectSummary struct {
	Name      string            `json:"name"`
	Dir       string            `json:"dir"`
	Problem   string            `json:"problem"`
	Paused    time.Time         `json:"paused,omitzero"`
	Questions []questionSummary `json:"questions"`
	Stuck     []itemSummary     `json:"stuck"`
	Running   []itemSummary     `json:"running"`
	Skipped   []itemSummary     `json:"skipped"`
	Ended     []itemSummary     `json:"ended"`
	Usage     usageSummary      `json:"usage"`
}

type itemSummary struct {
	Item string    `json:"item"`
	Name string    `json:"name"`
	URL  string    `json:"url"`
	Rule string    `json:"rule,omitempty"`
	Time time.Time `json:"time,omitzero"`
	Text string    `json:"text"`
	Runs int       `json:"runs,omitempty"`
}

type questionSummary struct {
	itemSummary
	ID string `json:"id"`
}

type usageSummary struct {
	Used  float64 `json:"used"`
	Limit float64 `json:"limit,omitempty"`
}

// report prints what a person has to know about the added directories.
func (p *program) report(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "for scripts")
	since := flags.Duration("since", reportSince, "how far back")
	given, err := parseMixed(flags, args)
	if err != nil {
		return err
	}
	if *since <= 0 {
		return fmt.Errorf("%w: --since needs a time above 0, for example 8h", errUsage)
	}
	dirs, err := p.dirs(ctx, given)
	if err != nil {
		return err
	}
	view := app.NewMonitor(app.Config{Home: p.home(), Exe: p.exe, Environ: p.environ}).Look(ctx)
	if view.Err != nil {
		return view.Err
	}
	added := lo.KeyBy(view.Projects, func(project app.ProjectView) string { return project.Dir })
	result := summary{Since: time.Now().Add(-*since), Running: view.Running, Projects: []projectSummary{}}
	for _, dir := range dirs {
		project, known := added[dir]
		if !known {
			return fmt.Errorf("%s is not added, so there is nothing to report: fabrk add %s", dir, dir)
		}
		result.Projects = append(result.Projects, summarize(project, result.Since))
	}
	if *asJSON {
		encoder := json.NewEncoder(p.out)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	if len(dirs) == 0 {
		return errNothingAdded
	}
	printSummary(p.out, result, *since)
	return nil
}

func summarize(project app.ProjectView, since time.Time) projectSummary {
	report := project.Report
	about := func(id, name, rule string, at time.Time, text string) itemSummary {
		return itemSummary{Item: id, Name: name, URL: report.Links[id], Rule: rule, Time: at, Text: text}
	}
	problem := lo.CoalesceOrEmpty(project.Problem, report.ConfigError)
	if project.Err != nil {
		problem = project.Err.Error()
	}
	return projectSummary{
		Name: project.Name, Dir: project.Dir, Problem: problem, Paused: report.Paused, Usage: usageSummary{Used: report.Usage.Used, Limit: report.Usage.Max},
		Questions: lo.Map(report.Questions, func(question model.QuestionReport, _ int) questionSummary {
			return questionSummary{itemSummary: about(question.ItemID, question.Name, question.Rule, question.Asked, question.Text), ID: question.ID}
		}),
		Stuck: lo.FilterMap(report.Verdicts, func(verdict model.Verdict, _ int) (itemSummary, bool) {
			asked := lo.ContainsBy(report.Questions, func(question model.QuestionReport) bool {
				return question.Rule == verdict.Rule && question.ItemID == verdict.ItemID
			})
			broken := verdict.State == model.VerdictStuck || verdict.State == model.VerdictError
			return about(verdict.ItemID, verdict.Name, verdict.Rule, time.Time{}, verdict.Why), broken && !asked
		}),
		Running: lo.FilterMap(report.Active, func(run model.Run, _ int) (itemSummary, bool) {
			return about(run.ItemID, run.ItemName, run.Rule, run.Started, report.Progress[run.ID]), !project.Ended[run.ID]
		}),
		Skipped: lo.Map(report.Skipped, func(skip model.SkipReport, _ int) itemSummary {
			return about(skip.ItemID, skip.Name, "", skip.Since, "")
		}),
		Ended: ended(project.Events, since, about),
	}
}

// ended has the last end of every item in every rule, the newest first.
func ended(events []model.Event, since time.Time, about func(id, name, rule string, at time.Time, text string) itemSummary) []itemSummary {
	type pair struct{ rule, item string }
	last := map[pair]itemSummary{}
	for _, event := range events {
		if event.Type != model.EventEnd && event.Type != model.EventDone || event.Time.Before(since) {
			continue
		}
		key := pair{event.Rule, event.Item}
		runs := last[key].Runs
		if event.Type == model.EventEnd {
			runs++
		}
		item := about(event.Item, event.Name, event.Rule, event.Time, event.Reason)
		item.Runs = runs
		last[key] = item
	}
	items := lo.Values(last)
	slices.SortFunc(items, func(a, b itemSummary) int {
		return lo.CoalesceOrEmpty(b.Time.Compare(a.Time), strings.Compare(a.Item+a.Rule, b.Item+b.Rule))
	})
	return items
}

func printSummary(out io.Writer, result summary, since time.Duration) {
	at := func(moment time.Time) string {
		if moment.IsZero() {
			return "-"
		}
		return moment.Local().Format("2 Jan 15:04")
	}
	section := func(title string, items []itemSummary) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(out, "\n  %s\n", title)
		printTable(out, lo.Map(items, func(item itemSummary, _ int) []string {
			text := app.Clean(item.Text)
			if item.Runs > 1 {
				text += fmt.Sprintf(" (%d runs)", item.Runs)
			}
			return []string{"  " + at(item.Time), item.Name, lo.CoalesceOrEmpty(item.Rule, "-"), text}
		}))
	}
	if !result.Running {
		fmt.Fprintln(out, "fabrk does not run, so this is the picture from before: fabrk start")
	}
	for index, project := range result.Projects {
		if index > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, project.Name)
		if project.Problem != "" {
			fmt.Fprintf(out, "  problem: %s\n", project.Problem)
		}
		if !project.Paused.IsZero() {
			fmt.Fprintf(out, "  paused since %s, until: fabrk resume\n", at(project.Paused))
		}
		if len(project.Questions) > 0 {
			fmt.Fprintln(out, "\n  WAITS FOR YOUR ANSWER, with: fabrk answer <id> \"<text>\"")
			for _, question := range project.Questions {
				fmt.Fprintf(out, "    %s  %s  %s  asked %s\n", question.ID, question.Name, question.Rule, at(question.Time))
				fmt.Fprintf(out, "      %s\n", strings.ReplaceAll(question.Text, "\n", "\n      "))
			}
		}
		section("STUCK, start again with: fabrk retry <item>", project.Stuck)
		section("RUNNING", project.Running)
		section("SKIPPED", project.Skipped)
		section("ENDED IN THE LAST "+strings.ToUpper(short(since)), project.Ended)
		if len(project.Questions)+len(project.Stuck)+len(project.Running)+len(project.Skipped)+len(project.Ended) == 0 {
			fmt.Fprintln(out, "  nothing happened, and nothing waits for you")
		}
		if project.Usage.Used > 0 || project.Usage.Limit > 0 {
			text := strconv.FormatFloat(project.Usage.Used, 'f', 2, 64)
			if project.Usage.Limit > 0 {
				text += " of " + strconv.FormatFloat(project.Usage.Limit, 'f', -1, 64)
			}
			fmt.Fprintf(out, "\n  used in 24 hours: %s\n", text)
		}
	}
}

// short is a duration without parts that are zero, such as 24h.
func short(duration time.Duration) string {
	text := duration.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
