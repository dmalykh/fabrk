package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// answer lists the open questions of the added directories, or answers one.
func (p *program) answer(ctx context.Context, args []string) error {
	words, err := parseMixed(flag.NewFlagSet("answer", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(words) == 1 || len(words) > 2 {
		return fmt.Errorf(`%w: give the id of the question and the answer in quotes, for example: fabrk answer k3m9x2p7q4ab "Yes"`, errUsage)
	}
	monitor := app.NewMonitor(app.Config{Home: p.home(), Exe: p.exe, Environ: p.environ})
	view := monitor.Look(ctx)
	if view.Err != nil {
		return view.Err
	}
	if len(words) == 0 {
		p.printQuestions(view)
		return nil
	}
	id, text := words[0], words[1]
	project, found := lo.Find(view.Projects, func(project app.ProjectView) bool {
		return lo.ContainsBy(project.Report.Questions, func(question model.QuestionReport) bool { return question.ID == id })
	})
	if !found {
		return fmt.Errorf("%s: %w", app.Clean(id), core.ErrNoQuestion)
	}
	if err := monitor.Answer(ctx, project.Dir, id, text); err != nil {
		return err
	}
	question, _ := lo.Find(project.Report.Questions, func(question model.QuestionReport) bool { return question.ID == id })
	next := lo.Ternary(question.Final, "answered, %s is done with %s/%s\n", "answered, %s goes on with %s/%s\n")
	fmt.Fprintf(p.out, next, question.Rule, project.Name, question.Name)
	if !view.Running {
		fmt.Fprintln(p.out, "fabrk does not run, start it with: fabrk start")
	}
	return nil
}

func (p *program) printQuestions(view app.Overview) {
	some := false
	for _, project := range view.Projects {
		for _, question := range project.Report.Questions {
			some = true
			fmt.Fprintf(p.out, "%s  %s/%s  %s  asked %s\n", question.ID, project.Name, question.Name, question.Rule, question.Asked.Local().Format("2 Jan 15:04"))
			fmt.Fprintf(p.out, "  %s\n\n", strings.ReplaceAll(question.Text, "\n", "\n  "))
		}
	}
	if !some {
		fmt.Fprintln(p.out, "no open questions")
		return
	}
	fmt.Fprintln(p.out, `answer one with: fabrk answer <id> "<text>"`)
}
