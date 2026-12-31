# fabrk

fabrk polls a trigger for items, checks a condition for each item, and runs a command. Everything is configured in HCL. It works with any tool: what it runs is in your configuration, not in fabrk. For GitHub and Linear there are built-in drivers, for everything else a command that prints JSON.

```
trigger (a driver, or a command that prints JSON) -> when (condition) -> run (a command) or question (for a person)
```

## Documentation

| | |
|---|---|
| [Configuration](docs/configuration.md) | Every field, with examples and recipes |
| [The `github` driver](docs/github.md) | Its settings, and the fields of issues and PRs |
| [The `linear` driver](docs/linear.md) | Its settings, and the fields of issues and projects |
| [The `manual` driver](docs/manual.md) | Tasks that you add by hand |
| [Questions to a person](docs/channels.md) | How a rule asks, and how the answer comes back: on the screen, on GitHub, or with your own commands |
| [Running it as a service](docs/service.md) | Start after a reboot with launchd or systemd |
| [Examples](examples) | [simple](examples/simple), and [github-flow](examples/github-flow): from an issue over reviews and red CI to a closed issue, [epics](examples/epics): one assignment starts all sub-issues of an epic in their order, [consensus](examples/consensus): three models answer the same question and a fourth run compares them, [sandbox](examples/sandbox): commands in a Docker container, [slack-review](examples/slack-review): reviews of the PRs that people link in a Slack channel, and [stacked-prs](examples/stacked-prs): an issue is built on top of the PR that blocks it |
| [Spec](docs/spec.md) | How it works inside, and why |

## Install

fabrk runs on macOS and Linux and needs `bash`.

With Homebrew:

```bash
brew tap dmalykh/fabrk https://github.com/dmalykh/fabrk
brew trust --formula dmalykh/fabrk/fabrk
brew install dmalykh/fabrk/fabrk
```

Homebrew asks for `brew trust` because the formula is not from its own list.

Or with Go 1.27:

```bash
go install github.com/dmalykh/fabrk/cmd/fabrk@latest
```

## Start

Create a directory with a file `fabrk.hcl`:

```hcl
variable "token" {
  sensitive = true
  command   = "gh auth token"
}
identity "me" {
  env = {
    GH_TOKEN = var.token
  }
}

trigger "issues" {
  driver   = "github"
  query    = "org:OWNER is:issue is:open label:ready"
  every    = "5m"
  identity = identity.me
}

rule "implement" {
  trigger  = trigger.issues
  identity = identity.me
  workdir  = "~/work/REPO"
  run      = "claude -p 'Read the issue ${item.url}, implement it and open a PR'"
}
```

Add the directory once. After that all commands work from anywhere, for all added directories:

```bash
fabrk add ~/fabrk/my-flow
fabrk validate   # is the configuration correct?
fabrk plan       # what would start now? Starts nothing
fabrk task "..." # add a task by hand, for a trigger with the driver manual
fabrk start      # work in the background, until fabrk stop
fabrk report     # what waits for you, what runs, what ended; --json for scripts
fabrk answer     # the open questions, and with an id and a text: answer one
fabrk            # the screen: every item, what happens with it, and why
```

These change what fabrk does with an item or a project, and each has a key on the screen:

```bash
fabrk retry ui#48 --note "use the new API"  # again, and the command reads the note
fabrk done ui#48             # this version is finished, without a run
fabrk done --all ~/my-flow   # the same for everything that would start now
fabrk skip ui#48             # stop its command and leave it alone, until fabrk unskip ui#48
fabrk pause ~/my-flow        # start nothing new, until fabrk resume
fabrk poll                   # ask all triggers now
```

`fabrk done --all` is for the first day: it also works before `fabrk add`, so the old issues and PRs start nothing and only new ones do.

The service notices `fabrk add` and `fabrk remove` while it works. A project with a mistake does not stop the others. To use a directory without adding it, name it: `fabrk validate .`

`fabrk start` keeps the environment of the terminal it was started in. Under launchd, systemd or Docker use `fabrk start --foreground`, so that they can start it again: [ready-made files](docs/service.md). Two of them end the running commands together with the service:

- **systemd:** set `KillMode=process` in the unit, then the commands go on.
- **Docker:** when the container stops, everything in it stops. The commands that ran count as failed and are tried again.

The screen shows its version at the bottom right, and when there is a newer one, how to get it. For this it asks GitHub for the newest release when it opens and then once an hour. `fabrk version` tells the same.

After an upgrade the service goes over to the new version by itself. A service of v0.14 or older cannot do that yet: run `fabrk stop` and `fabrk start` once.

## Triggers

- **`driver = "github"`** gives issues or PRs with the fields a flow needs: `blocked_by`, `pr`, `ci`, `needs_review`, `approved`, `unanswered` and more. [All fields](docs/github.md).
- **`driver = "linear"`** gives issues or projects of Linear, with `status_type`, `blocked_by`, `open_sub_issues`, `open_issues` and more. [All fields](docs/linear.md).
- **`driver = "manual"`** gives the tasks that you add with `fabrk task "Fix the login"`, or with `n` on the screen: work that is in no other trigger. [How](docs/manual.md).
- **`command = "..."`** runs anything that prints JSON: one array, or one object per line. Its fields are the fields of `item`, and `id` says which of them identifies an item. See [simple](examples/simple).

## Questions to a person

A command that cannot decide something writes a question to the file `$FABRK_QUESTION` and ends. fabrk holds the item, shows the question, and runs the rule again with the answer. A `channel` also brings it to where the person is:

```hcl
channel "owner" {
  driver   = "github"
  identity = identity.me
  owner    = "ann"
  label    = "needs-owner"
}

rule "implement" {
  # …
  ask = channel.owner
}
```

The owner also hears there when the rule gives up. Instead of the driver, `send` and `receive` can be your own commands. [How](docs/channels.md).

## The screen

```
Service:  running since 18:09                          <?>     Help     <r> Restart      <i> Identity   <0> all
Project:  all                                          <:q>    Quit     <w> Waiting                     <1> backend
Identity: all                                          <q>     Back     <s> Start/stop                  <2> ui
Items:    1 running  1 queued  1 settling  114 waiting <enter> Open     </> Filter
Problems: no problems                                  <l>     Output   <:> Command
┌────────────────────────────────────────────────────────── Items(all)[3] ───────────────────────────────────────────────────────────┐
│ ITEM         TYPE   TITLE                 RULE    IDENTITY  STATE       FINISHED           WHY                                     │
│ backend#315  pr     Add the health check  fix     writer    running 4m  review ✓           as writer                               │
│ ui#85        issue  Show the clock        work    writer    queued      -                  no free slot, limit: 3 in total         │
│ design#135   pr     Design of the queue   review  reviewer  settling    review ✓ → fix ✓   settles until 18:34:57                  │
└────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────┘
<items>
```

- **Queued** items start by themselves as soon as they can: when a slot is free, or at the time of a retry. **Settling** items start by themselves too, when the `settle` time of their rule is over. **Waiting** items have a condition that is still false: `w` shows them, with the first false condition and how many more there are. Those closest to starting come first.
- **Tasks are under what they belong to**: a sub-issue under its issue, and a PR under the issue it closes. The most urgent item decides where its family is. A grey parent is only there to show the way. `T` switches to one plain list. For a trigger with a `command`, [`parent`](docs/configuration.md#trigger) says what belongs to what.
- **Items that need you** have their own color and show at once. They have an open [question](docs/channels.md): from a run, or from a rule with [`question`](docs/configuration.md#question) instead of a command, for work that only a person can do.

The keys are those of [k9s](https://k9scli.io) wherever both have the same thing.

- **`q`** or **`esc`** goes back. **`:q`** or `ctrl-c` leaves the screen.
- **`enter`** opens an item: every rule with its conditions (`✓` true, `✗` false, with the current value), its runs and its history. `enter` on a run shows its output while it is written, and `l` opens the newest one at once.
- **`0`** to **`9`**, **`t`**, **`R`**, **`i`** and **`/`** filter by project, type (PR, issue, …), rule, identity and text.
- **`:rules`** lists the rules with their conditions and how many items each one has. `enter` shows the items of a rule as this rule sees them, `d` all its settings and how many items each condition holds back. **`:triggers`** lists the triggers: what they ask for, how many items they found, and if the last poll worked; `enter` and `d` do the same there. **`:dirs`** and **`:events`** are two more lists; `-` goes to the last one. `:` shows all commands, and `tab` completes one.
- **`o`** opens the page of an item in the browser. Its link is also in the title of the item page, and a click on any link opens it. A link under the mouse is underlined, and the pointer becomes a hand if your terminal can do that.
- **`a`** answers the question of an item.
- **`n`** writes a new task, when a trigger has [`driver = "manual"`](docs/manual.md).
- **`r`** starts the selected item now, with the rule in its line. A stuck, settling or retrying item starts at once. One that waits, needs you, is done or has a mistake starts after a `y`, although its conditions say no. Only the limits still count, and a command that runs is not stopped. In the list of rules, `r` runs a rule now: it asks the trigger at once and starts what is ready, without `settle` or the pause before a retry. **`s`** starts or stops the service; in an output it switches autoscroll. `?` shows all keys.
- **`c`** starts an item again like `r`, with a note. The next run finds it at the end of the file `$FABRK_ANSWERS`.
- **`x`** skips an item: its command stops, and no rule touches it until `x` is pressed again, also when it leaves its trigger and comes back. **`m`** marks the work of the rule in the line as done, without a run. **`P`** pauses the project or goes on, and **`u`** asks its triggers now.
- **`g`** goes to the top, **`G`** to the bottom, `ctrl-f` and `ctrl-b` move by a page, and the mouse wheel scrolls. To select text with the mouse, hold `option` (iTerm2) or `shift` (most others).
- Closing the screen stops nothing, and stopping the service does not touch commands that run.
- Secrets are shown as `***`. While the configuration has a mistake and fabrk cannot find out what is secret, the output of runs stays hidden.

The log of the service is in `~/.fabrk/service.log`:

```
18:32:57  demo  + new       backend#315
18:32:57  demo  … settling  backend#315           review    settles until 18:34:57
18:34:58  demo  ▶ start     backend#315           review    as reviewer, run dyiki662l6xh
18:39:05  demo  ✓ end       backend#315           review    4m7s
```

For scripts, `.fabrk/report.json` in the project has the current picture, `.fabrk/events.jsonl` the history, and `.fabrk/runs/<run-id>/` the output of a run.

## `id`, `key` and `done_when`

- **`id` says which item it is.** Only one run per `id` works at a time, for all rules and all configurations on this computer. Only the entries of one [`for_each`](docs/configuration.md#for_each) run together.
- **`key` says which version of the item it is**, for example the last commit of a PR. A rule handles each version once. Without `key`, it handles the item once, until `when` turns false or the item leaves the trigger.
- **`done_when` says when the work is finished**, if the end of the command does not say it. fabrk then closes the session. If the command ends earlier, it is started again.

A run that fails is started again after 1, 5 and 15 minutes, and is then shown as stuck. With `ask`, the channel hears of it too.

Changes in HCL files are used at once, without a restart. A file with a mistake changes nothing until it is repaired.

## Secrets

Put them into `secret.vars` next to your HCL files (`name = "value"`, mode 0600) or into the environment as `FABRK_VAR_<name>`. A variable can also get its value from a program: `command = "gh auth token --user me"`. Declare secrets with `sensitive = true` and give them to an `identity`. Add `secret.vars` and `.fabrk/` to `.gitignore`.

## Safety

- **Commands run as you.** They can read and change everything that you can. fabrk is not a sandbox, but [you can put one around a command](examples/sandbox). An `identity` separates environment variables, not access to files.
- **Who can edit the configuration can run commands with your tokens.** Keep it outside every `workdir`, so that no agent can change it.
- **Text reaches the agent.** In public repositories anybody can write a comment. Filter by author in the trigger or in `when`.
- Item values in commands may contain only letters, digits and `. _ : / # @ -`, and may not start with `#` or `-`. Everything else is in `FABRK_ITEM` as JSON.
- A trigger for GitHub must name an `org:`, `repo:` or `user:`, or it would search all of GitHub.

## Licence

[MIT](LICENSE)
