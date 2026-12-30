package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func (p *program) validate(ctx context.Context, args []string) error {
	apps, err := p.apps(ctx, "validate", args)
	if err != nil {
		return err
	}
	var problems []error
	for _, project := range apps {
		if err := project.Load(ctx); err != nil {
			problems = append(problems, inDir(project, err))
			continue
		}
		printFlow(project.Out(p.out), project)
		for _, warning := range project.Warnings(ctx) {
			fmt.Fprintln(p.out, "  warning: "+warning)
		}
	}
	return errors.Join(problems...)
}

// printFlow shows each trigger with its rules.
func printFlow(out io.Writer, project *app.App) {
	cfg := project.Project()
	fmt.Fprintf(out, "%s: ok, %s, %s\n", project.Dir(), count(len(cfg.Triggers), "trigger", "triggers"), count(len(lo.UniqBy(cfg.Rules, groupOf)), "rule", "rules"))
	for _, trigger := range cfg.Triggers {
		fmt.Fprintf(out, "\n  %s   every %s   as %s\n", trigger.Name, interval(trigger.Every), trigger.Identity.Name)
		for _, rule := range cfg.Rules {
			if rule.Trigger == trigger.Name {
				who := lo.Ternary(rule.Question != nil, "only asks", "as "+rule.Identity.Name)
				fmt.Fprintf(out, "    %s   %s   %s\n", rule.Name, who, conditions(rule))
			}
		}
	}
	fmt.Fprintln(out)
}

// groupOf is the rule as it is written: the entries of a for_each are one.
func groupOf(rule model.Rule) string {
	group, _ := model.SplitRule(rule.Name)
	return group
}

func conditions(rule model.Rule) string {
	parts := []string{"always"}
	if rule.WhenText != "" {
		parts[0] = "when " + rule.WhenText
	}
	if rule.DoneWhenText != "" {
		parts = append(parts, "done when "+rule.DoneWhenText)
	}
	if rule.Ask != "" {
		parts = append(parts, lo.Ternary(rule.Question != nil, "with ", "asks ")+rule.Ask)
	}
	return strings.Join(parts, "   ")
}

func count(number int, one, many string) string {
	if number == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", number, many)
}

// interval is a duration as people write it: 5m, not 5m0s.
func interval(duration time.Duration) string {
	text := duration.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
