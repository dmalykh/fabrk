package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func (p *program) plan(ctx context.Context, args []string) error {
	apps, err := p.apps(ctx, "plan", args)
	if err != nil {
		return err
	}
	if err := load(ctx, apps); err != nil {
		return err
	}
	var problems []error
	for _, project := range apps {
		verdicts, err := project.Plan(ctx)
		if err != nil {
			problems = append(problems, inDir(project, err))
			continue
		}
		out := project.Out(p.out)
		fmt.Fprintf(out, "%s: %s would start\n", project.Dir(), count(lo.CountBy(verdicts, func(verdict model.Verdict) bool {
			return verdict.State == model.VerdictStart
		}), "run", "runs"))
		printTable(out, append([][]string{{"RULE", "ITEM", "KEY", "DECISION"}}, lo.Map(verdicts, func(verdict model.Verdict, _ int) []string {
			return []string{verdict.Rule, app.Clean(verdict.Label()), lo.CoalesceOrEmpty(app.Clean(verdict.Key), "-"), decision(verdict)}
		})...))
	}
	return errors.Join(problems...)
}

func decision(verdict model.Verdict) string {
	state, why := string(verdict.State), app.Clean(verdict.Why)
	if why == "" || strings.HasPrefix(why, state+":") {
		return lo.CoalesceOrEmpty(why, state)
	}
	return state + ": " + why
}

const columnGap = 3

func printTable(out io.Writer, rows [][]string) {
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, columnGap, ' ', 0)
	for _, row := range rows {
		fmt.Fprintln(table, "  "+strings.Join(row, "\t"))
	}
	_ = table.Flush()
	_, _ = io.WriteString(out, text.String()) // in one piece, so that secrets are found
}
