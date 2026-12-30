// fabrk polls triggers, checks conditions and runs commands, all configured in HCL.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/pkg/realpath"
)

const usage = `fabrk polls triggers, checks conditions and runs commands, all configured in HCL.

  fabrk                       the screen: every item, what happens with it, and why
  fabrk add <dir>...          remember project directories, for example: fabrk add .
  fabrk remove <dir>...       forget them, nothing in them is touched
  fabrk validate [dir...]     is the configuration correct? Shows the flow, asks nobody
  fabrk plan [dir...]         poll once and show what would start now; starts nothing
  fabrk task "<text>"         add a task to a trigger with the driver manual; --dir and --trigger say which one
  fabrk task remove <id>      take it out again
  fabrk report [dir...]       what waits for you, what runs, what ended; --since 8h, and --json for scripts
  fabrk answer                the questions that wait for you
  fabrk answer <id> "<text>"  answer one; its rule then goes on
  fabrk retry <item>          start an item again; --note "<text>" tells its command something, --rule says which rule
  fabrk done <item>           this version of the item is finished, without a run
  fabrk done --all <dir>...   the same for everything that would start now, also before fabrk add
  fabrk skip <item>           stop its command, and leave the item alone until: fabrk unskip <item>
  fabrk pause [dir...]        start nothing new until: fabrk resume [dir...]; running commands go on
  fabrk poll [dir...]         ask all triggers now
  fabrk start                 start the service in the background, for all added directories
  fabrk start --foreground    the same in this terminal until Ctrl+C, for launchd, systemd or Docker
  fabrk stop                  stop the service; running commands go on
  fabrk version               the version, and if there is a newer one

All commands work from anywhere. Without [dir...] they work on all added directories.
An <item> is its name on the screen, its id or its link; --dir <dir> says in which project.
The service notices add, remove and changed configurations while it works.
`

const (
	codeOK    = 0
	codeError = 1
	codeUsage = 2
)

var (
	errUsage        = errors.New("wrong usage") // a mistake in the arguments
	errNothingAdded = errors.New("no directories added yet, add one with: fabrk add <dir>")
)

// replaced are the commands of 0.1.
var replaced = map[string]string{
	"run":    "fabrk start (or in this terminal: fabrk start --foreground)",
	"ps":     "fabrk",
	"output": "fabrk, and open the item and then its run",
	"check":  "fabrk validate",
	"dry":    "fabrk plan",
}

// noDirectoryError is the command that was called without a directory.
type noDirectoryError string

func (e noDirectoryError) Error() string {
	return fmt.Sprintf("%s needs a directory, for example: fabrk %s .", string(e), string(e))
}

// program is one call of fabrk.
type program struct {
	out     io.Writer
	errOut  io.Writer
	exe     string
	environ []string
	// terminal says if a person sees the output and can press keys.
	terminal bool
	version  string
	releases core.Releases
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "wrap" {
		os.Exit(app.Wrap(os.Args[2]))
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fabrk:", err)
		os.Exit(codeError)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	p := &program{out: os.Stdout, errOut: os.Stderr, exe: exe, environ: os.Environ(), terminal: term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), version: builtVersion()}
	p.releases = app.NewReleases(p.logger())
	code := p.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func (p *program) run(ctx context.Context, args []string) int {
	commands := map[string]func(context.Context, []string) error{
		"add": p.add, "remove": p.remove, "validate": p.validate, "plan": p.plan, "task": p.task, "report": p.report, "answer": p.answer, "retry": p.retry, "done": p.done, "skip": p.skip, "unskip": p.unskip, "pause": p.pause, "resume": p.resume, "poll": p.poll, "start": p.start, "stop": p.stop, "version": p.showVersion, "help": p.help,
		"": func(ctx context.Context, _ []string) error { return p.show(ctx) },
	}
	name := ""
	if len(args) > 0 {
		name, args = lo.CoalesceOrEmpty(strings.TrimLeft(args[0], "-"), args[0]), args[1:]
	}
	if name == "h" {
		name = "help"
	}
	if instead, old := replaced[name]; old {
		fmt.Fprintf(p.errOut, "fabrk: there is no %s any more, use: %s\n", name, instead)
		return codeUsage
	}
	command, ok := commands[name]
	if !ok {
		fmt.Fprintf(p.errOut, "fabrk: unknown command %q, see fabrk help\n", name)
		return codeUsage
	}
	err := command(ctx, args)
	var noDirectory noDirectoryError
	switch {
	case err == nil:
		return codeOK
	case errors.Is(err, flag.ErrHelp):
		_ = p.help(ctx, nil)
		return codeOK
	case errors.As(err, &noDirectory):
		fmt.Fprintln(p.errOut, "fabrk:", noDirectory)
		return codeUsage
	case errors.Is(err, errUsage):
		fmt.Fprintf(p.errOut, "fabrk: %s, see fabrk help\n", err)
		return codeUsage
	default:
		fmt.Fprintln(p.errOut, err)
		return codeError
	}
}

func (p *program) help(context.Context, []string) error {
	_, err := io.WriteString(p.out, usage)
	return err
}

// parse returns the arguments that are not flags.
func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	flags.SetOutput(io.Discard)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	return flags.Args(), nil
}

func (p *program) home() string {
	home, _ := lo.Find(p.environ, func(entry string) bool { return strings.HasPrefix(entry, "HOME=") })
	return strings.TrimPrefix(home, "HOME=")
}

func (p *program) logger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// dirs returns the given directories, or else all added ones.
func (p *program) dirs(ctx context.Context, given []string) ([]string, error) {
	if len(given) == 0 {
		var err error
		if given, err = app.NewRegistry(p.logger(), p.home()).List(ctx); err != nil {
			return nil, err
		}
	}
	resolved := make([]string, 0, len(given))
	for _, dir := range given {
		path, err := realpath.Resolve(dir)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, path)
	}
	return lo.Uniq(resolved), nil
}

// apps creates one App per directory.
func (p *program) apps(ctx context.Context, name string, args []string) ([]*app.App, error) {
	given, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args)
	if err != nil {
		return nil, err
	}
	dirs, err := p.dirs(ctx, given)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, errNothingAdded
	}
	return p.open(dirs)
}

func (p *program) open(dirs []string) ([]*app.App, error) {
	apps := make([]*app.App, 0, len(dirs))
	for _, dir := range dirs {
		project, err := app.New(app.Config{Dir: dir, Home: p.home(), Exe: p.exe, Environ: p.environ, Out: p.out})
		if err != nil {
			return nil, err
		}
		apps = append(apps, project)
	}
	return apps, nil
}

// load reads all configurations and reports the mistakes of all of them.
func load(ctx context.Context, apps []*app.App) error {
	return errors.Join(lo.Map(apps, func(project *app.App, _ int) error { return inDir(project, project.Load(ctx)) })...)
}

func inDir(project *app.App, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", project.Dir(), err)
}
