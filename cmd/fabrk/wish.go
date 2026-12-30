package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/cmd/fabrk/screen"
	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// found is an item that a person named.
type found struct {
	project app.ProjectView
	id      string
	name    string
}

func (f found) String() string { return f.project.Name + "/" + f.name }

// wish is what a command about one item got.
type wish struct {
	*app.Monitor
	view app.Overview
	item found
	rule string
	note string
}

// oneItem reads the arguments of a command about one item, and finds it.
func (p *program) oneItem(ctx context.Context, name string, args []string, withNote bool) (wish, error) {
	var dirs []string
	w := wish{Monitor: app.NewMonitor(app.Config{Home: p.home(), Exe: p.exe, Environ: p.environ})}
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.Func("dir", "the project directory", func(dir string) error {
		dirs = append(dirs, dir)
		return nil
	})
	if name == "retry" || name == "done" {
		flags.StringVar(&w.rule, "rule", "", "the name of the rule")
	}
	if withNote {
		flags.StringVar(&w.note, "note", "", "a text for the next run")
	}
	words, err := parseMixed(flags, args)
	if err != nil {
		return wish{}, err
	}
	if len(words) != 1 {
		return wish{}, fmt.Errorf("%w: name one item as the screen shows it, for example: fabrk %s ui#48", errUsage, name)
	}
	if dirs, err = p.dirs(ctx, dirs); err != nil {
		return wish{}, err
	}
	if w.view = w.Look(ctx); w.view.Err != nil {
		return wish{}, w.view.Err
	}
	w.view.Projects = lo.Filter(w.view.Projects, func(project app.ProjectView, _ int) bool { return slices.Contains(dirs, project.Dir) })
	w.item, err = findItem(w.view, words[0])
	return w, err
}

// findItem looks for a name, an id or a link in the last picture of all projects.
func findItem(view app.Overview, word string) (found, error) {
	var matches []found
	for _, project := range view.Projects {
		names := map[string]string{}
		for _, skipped := range project.Report.Skipped {
			names[skipped.ItemID] = skipped.Name
		}
		for _, run := range project.Report.Active {
			names[run.ItemID] = run.Label()
		}
		for _, verdict := range project.Report.Verdicts {
			names[verdict.ItemID] = verdict.Label()
		}
		for id, name := range names {
			if word == id || word == name || word == project.Report.Links[id] {
				matches = append(matches, found{project: project, id: id, name: name})
			}
		}
	}
	switch len(matches) {
	case 0:
		return found{}, fmt.Errorf("%s: fabrk knows no item with this name; the screen shows all of them, w also those that wait", app.Clean(word))
	case 1:
		return matches[0], nil
	default:
		names := lo.Uniq(lo.Map(matches, func(match found, _ int) string { return "  --dir " + match.project.Dir }))
		slices.Sort(names)
		return found{}, fmt.Errorf("%d items have the name %s, say which one, or give its link:\n%s", len(matches), app.Clean(word), strings.Join(names, "\n"))
	}
}

func (p *program) sayRunning(running bool, after string) {
	if !running {
		fmt.Fprintln(p.out, "fabrk does not run, "+after+": fabrk start")
	}
}

func (p *program) retry(ctx context.Context, args []string) error {
	w, err := p.oneItem(ctx, "retry", args, true)
	if err != nil {
		return err
	}
	rules, force, err := screen.Restart(w.item.project, w.item.id, w.rule)
	if err != nil {
		return err
	}
	if force && !w.item.project.Running { // it would start at a moment that nobody expects
		return fmt.Errorf("fabrk does not run, start it with: fabrk start")
	}
	for _, rule := range rules {
		if err := w.Do(ctx, w.item.project.Dir, model.Request{Rule: rule, ItemID: w.item.id, Force: force, Note: strings.TrimSpace(w.note)}); err != nil {
			return err
		}
	}
	fmt.Fprintf(p.out, "%s starts again: %s\n", w.item, strings.Join(rules, ", "))
	p.sayRunning(w.view.Running, "it counts after")
	return nil
}

// done marks one item, or everything that would start now.
func (p *program) done(ctx context.Context, args []string) error {
	if rest := lo.Without(args, "--all", "-all"); len(rest) < len(args) {
		return p.doneAll(ctx, rest)
	}
	w, err := p.oneItem(ctx, "done", args, false)
	if err != nil {
		return err
	}
	return p.mark(ctx, []string{w.item.project.Dir}, model.Request{Rule: w.rule, ItemID: w.item.id}, w.item.String())
}

func (p *program) doneAll(ctx context.Context, args []string) error {
	given, err := parseDirs("done --all", args)
	if err != nil {
		return err
	}
	dirs, err := p.dirs(ctx, given)
	if err != nil {
		return err
	}
	return p.mark(ctx, dirs, model.Request{All: true}, "everything that would start now")
}

func (p *program) mark(ctx context.Context, dirs []string, request model.Request, what string) error {
	projects, err := p.open(dirs)
	if err != nil {
		return err
	}
	if err := load(ctx, projects); err != nil {
		return err
	}
	var problems []error
	for _, project := range projects {
		marked, asked, err := project.MarkDone(ctx, request)
		switch {
		case err != nil:
			problems = append(problems, inDir(project, err))
		case asked:
			fmt.Fprintf(p.out, "%s: the service marks %s as done\n", project.Name(), what)
		case len(marked) == 0:
			fmt.Fprintf(p.out, "%s: nothing to mark, no rule would start for %s\n", project.Name(), lo.Ternary(request.All, "any item", what))
		default:
			out := project.Out(p.out)
			fmt.Fprintf(out, "%s: marked as done, without a run\n", project.Name())
			printTable(out, append([][]string{{"RULE", "ITEM", "KEY"}}, lo.Map(marked, func(verdict model.Verdict, _ int) []string {
				return []string{verdict.Rule, app.Clean(verdict.Label()), app.Clean(verdict.Key)}
			})...))
		}
	}
	return errors.Join(problems...)
}

func (p *program) skip(ctx context.Context, args []string) error {
	return p.skipOrNot(ctx, "skip", args, model.ActSkip, "%s is skipped until: fabrk unskip %s\n")
}

func (p *program) unskip(ctx context.Context, args []string) error {
	return p.skipOrNot(ctx, "unskip", args, model.ActUnskip, "%s is not skipped any more\n")
}

func (p *program) skipOrNot(ctx context.Context, name string, args []string, act model.Act, text string) error {
	w, err := p.oneItem(ctx, name, args, false)
	if err != nil {
		return err
	}
	if act == model.ActUnskip && !lo.ContainsBy(w.item.project.Report.Skipped, func(skipped model.SkipReport) bool { return skipped.ItemID == w.item.id }) {
		return fmt.Errorf("%s is not skipped", w.item)
	}
	if err := w.Do(ctx, w.item.project.Dir, model.Request{Act: act, ItemID: w.item.id}); err != nil {
		return err
	}
	if act == model.ActSkip {
		fmt.Fprintf(p.out, text, w.item, w.item.name)
	} else {
		fmt.Fprintf(p.out, text, w.item)
	}
	p.sayRunning(w.view.Running, "it counts after")
	return nil
}

func (p *program) pause(ctx context.Context, args []string) error {
	return p.wholeProjects(ctx, "pause", args, model.ActPause, "nothing new starts until: fabrk resume; running commands go on")
}

func (p *program) resume(ctx context.Context, args []string) error {
	return p.wholeProjects(ctx, "resume", args, model.ActResume, "commands start again")
}

func (p *program) poll(ctx context.Context, args []string) error {
	running, err := app.ServiceRunning(p.home())
	if err != nil {
		return err
	}
	if !running {
		return errors.New("fabrk does not run, start it with: fabrk start")
	}
	return p.wholeProjects(ctx, "poll", args, model.ActPoll, "all triggers are asked now")
}

func (p *program) wholeProjects(ctx context.Context, name string, args []string, act model.Act, text string) error {
	projects, err := p.apps(ctx, name, args)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if err := project.Do(ctx, model.Request{Act: act}); err != nil {
			return inDir(project, err)
		}
		fmt.Fprintf(p.out, "%s: %s\n", project.Name(), text)
	}
	running, err := app.ServiceRunning(p.home())
	p.sayRunning(running || err != nil, "it counts after")
	return nil
}
