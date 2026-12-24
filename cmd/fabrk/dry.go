package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func (p *program) dry(ctx context.Context, args []string) error {
	apps, err := p.apps(ctx, "dry", args)
	if err != nil {
		return err
	}
	if err := load(ctx, apps); err != nil {
		return err
	}
	var problems []error
	for _, project := range apps {
		verdicts, err := project.Dry(ctx)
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
	if verdict.Why == "" {
		return string(verdict.State)
	}
	return string(verdict.State) + ": " + app.Clean(verdict.Why)
}
