package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	columnGap = 3
	silence   = 30 * time.Second // the loop saves its report more often
)

// importance: an item has one line, for the rule with the first of these states.
var importance = []model.VerdictState{
	model.VerdictRunning, model.VerdictStuck, model.VerdictError, model.VerdictRetry, model.VerdictSettling, model.VerdictLimit,
	model.VerdictStart, model.VerdictWaits, model.VerdictPoll, model.VerdictDone,
}

func (p *program) ps(ctx context.Context, args []string) error {
	apps, err := p.apps(ctx, "ps", args)
	if err != nil {
		return err
	}
	var problems []error
	for index, project := range apps {
		if index > 0 {
			fmt.Fprintln(p.out)
		}
		status, err := project.Status(ctx)
		if err != nil {
			problems = append(problems, inDir(project, err))
			continue
		}
		_ = project.Load(ctx) // only to know its secrets, ps must work with a broken configuration
		printStatus(project.Out(p.out), project.Name(), status)
	}
	return errors.Join(problems...)
}

func printStatus(out io.Writer, name string, status app.Status) {
	report := status.Report
	if report.Time.IsZero() {
		fmt.Fprintf(out, "%s   has not run yet\n", name)
		return
	}
	fmt.Fprintf(out, "%s   %s   config loaded %s   %s\n", name, liveness(status), clock(report.ConfigLoaded), capacity(report))
	if report.ConfigError != "" {
		fmt.Fprintln(out, "  configuration error: "+app.Clean(report.ConfigError))
	}
	shown := map[string]bool{}
	for _, source := range report.Sources {
		fmt.Fprintf(out, "\nsource %s   %s   %s\n", source.Name, count(len(source.ItemIDs), "item", "items"), polls(source, status.Running))
		if source.Error != "" {
			fmt.Fprintln(out, "  last poll failed: "+app.Clean(source.Error))
		}
		printTable(out, lo.Map(source.ItemIDs, func(id string, _ int) []string {
			shown[id] = true
			return itemRow(report, source, id)
		}))
	}
	gone := lo.Reject(report.Active, func(run model.Run, _ int) bool { return shown[run.ItemID] })
	if len(gone) > 0 {
		fmt.Fprintln(out, "\nrunning, but not in a source any more (close an open session by hand)")
		printTable(out, lo.Map(gone, func(run model.Run, _ int) []string { return runRow(run, "") }))
	}
}

func liveness(status app.Status) string {
	seen := status.Report.Time
	switch {
	case !status.Running:
		return "not running, last seen " + clock(seen)
	case time.Since(seen) > silence:
		return "running, but silent since " + clock(seen)
	default:
		return "running since " + clock(status.Report.Started)
	}
}

func capacity(report model.Report) string {
	interactive := lo.CountBy(report.Active, func(run model.Run) bool { return run.Interactive })
	text := fmt.Sprintf("%d of %d runs", len(report.Active)-interactive, report.MaxParallel)
	if interactive > 0 {
		text += fmt.Sprintf(", %d interactive", interactive)
	}
	return text
}

func polls(source model.SourceReport, running bool) string {
	if source.Polled.IsZero() {
		return "not polled yet"
	}
	text := "polled " + short(time.Since(source.Polled)) + " ago"
	if running {
		text += "   next in " + short(max(0, time.Until(source.Next)))
	}
	return text
}

func itemRow(report model.Report, source model.SourceReport, id string) []string {
	verdicts := lo.Filter(report.Verdicts, func(verdict model.Verdict, _ int) bool {
		return verdict.ItemID == id && slices.Contains(source.Rules, verdict.Rule)
	})
	if run, running := lo.Find(report.Active, func(run model.Run) bool { return run.ItemID == id }); running {
		own, _ := lo.Find(verdicts, func(verdict model.Verdict) bool { return verdict.Rule == run.Rule })
		return runRow(run, strings.TrimPrefix(own.Why, "run "+run.ID))
	}
	for _, state := range importance {
		if verdict, found := lo.Find(verdicts, func(verdict model.Verdict) bool { return verdict.State == state }); found {
			return []string{app.Clean(verdict.Label()), verdict.Rule, string(state), app.Clean(verdict.Why)}
		}
	}
	reasons := lo.Map(verdicts, func(verdict model.Verdict, _ int) string { return verdict.Rule + ": " + app.Clean(verdict.Why) })
	name := id
	if len(verdicts) > 0 {
		name = verdicts[0].Label()
	}
	return []string{app.Clean(name), "-", "no rule", strings.Join(reasons, "; ")}
}

func runRow(run model.Run, more string) []string {
	return []string{app.Clean(run.Label()), run.Rule, "running " + short(time.Since(run.Started)), "run " + run.ID + " as " + run.Identity + app.Clean(more)}
}

func printTable(out io.Writer, rows [][]string) {
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, columnGap, ' ', 0)
	for _, row := range rows {
		fmt.Fprintln(table, "  "+strings.Join(row, "\t"))
	}
	_ = table.Flush()
	_, _ = io.WriteString(out, text.String()) // in one piece, so that secrets are found
}

// short is a duration without small parts: 40s, 12m, 3h, 2d.
func short(duration time.Duration) string {
	switch {
	case duration < time.Minute:
		return fmt.Sprintf("%ds", int(duration.Seconds()))
	case duration < time.Hour:
		return fmt.Sprintf("%dm", int(duration.Minutes()))
	case duration < 48*time.Hour:
		return fmt.Sprintf("%dh", int(duration.Hours()))
	default:
		return fmt.Sprintf("%dd", int(duration.Hours()/24))
	}
}

func clock(at time.Time) string {
	at = at.Local()
	if at.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("2 Jan 15:04")
}
