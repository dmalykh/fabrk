# fabrk

fabrk polls a source of items, checks a condition for each item, and runs a command. Everything is configured in HCL. It works with any tool: what it runs is in your configuration, not in fabrk. For GitHub there is a built-in driver, for everything else a command that prints JSON.

```
source (a driver, or a command that prints JSON) -> when (condition) -> run (a command)
```

## Documentation

| | |
|---|---|
| [Configuration](docs/configuration.md) | Every field, with examples and recipes |
| [The `github` driver](docs/github.md) | Its settings, and the fields of issues and PRs |
| [Examples](examples) | [simple](examples/simple), and [github-flow](examples/github-flow): from an issue over reviews and red CI to a closed issue |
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

For a new version: push a tag, then change `tag` and `revision` in `Formula/fabrk.rb`.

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

source "issues" {
  driver   = "github"
  query    = "org:OWNER is:issue is:open label:ready"
  every    = "5m"
  identity = identity.me
}

rule "implement" {
  source   = source.issues
  identity = identity.me
  workdir  = "~/work/REPO"
  run      = "claude -p 'Read the issue ${item.url}, implement it and open a PR'"
}
```

Add the directory once. After that all commands work from anywhere, for all added directories:

```bash
fabrk add ~/fabrk/my-flow
fabrk check   # is the configuration correct?
fabrk dry     # what would start now? Starts nothing
fabrk run     # work until Ctrl+C
fabrk ps      # in another terminal: what happens with every item, and why
```

`fabrk run` notices `fabrk add` and `fabrk remove` while it works. A project with a mistake does not stop the others. To use a directory without adding it, name it: `fabrk check .`

## Sources

- **`driver = "github"`** gives issues or PRs with the fields a flow needs: `blocked_by`, `pr`, `ci`, `needs_review`, `approved`, `unanswered` and more. [All fields](docs/github.md).
- **`command = "..."`** runs anything that prints JSON: one array, or one object per line. Its fields are the fields of `item`, and `id` says which of them identifies an item. See [simple](examples/simple).

## What is going on

```
demo   running since 10:34   config loaded 10:34   1 of 3 runs

source issues   3 items   polled 1s ago   next in 4m
  p#1   implement   running 2s   run 6cv536kly43u as me
  p#2   implement   waits        length(item.blocked_by) == 0   [item.blocked_by = ["p#1"]]
  p#3   implement   waits        contains(item.labels, "ready")   [item.labels = ["idea"]]
```

`fabrk run` prints only what happens:

```
18:32:57  demo  + new     backend#315
18:32:57  demo  … queued  backend#315           review    settles until 18:34:57
18:34:58  demo  ▶ start   backend#315           review    as reviewer, run dyiki662l6xh
18:39:05  demo  ✓ end     backend#315           review    4m7s
```

**Queued** items start by themselves. **Waiting** items have a condition that is still false. `fabrk ps` names the parts of `when` that are false, with the current values. The history is in `.fabrk/events.jsonl`, and `fabrk output <run-id>` prints the result of a run.

## `id`, `key` and `done_when`

- **`id` says which item it is.** Only one run per `id` works at a time, for all rules and all configurations on this computer.
- **`key` says which version of the item it is**, for example the last commit of a PR. A rule handles each version once. Without `key`, it handles the item once, until `when` turns false or the item leaves the source.
- **`done_when` says when the work is finished**, if the end of the command does not say it. fabrk then closes the session. If the command ends earlier, it is started again.

A run that fails is started again after 1, 5 and 15 minutes, and is then shown as stuck.

Changes in HCL files are used at once, without a restart. A file with a mistake changes nothing until it is repaired.

## Secrets

Put them into `secret.vars` next to your HCL files (`name = "value"`, mode 0600) or into the environment as `FABRK_VAR_<name>`. A variable can also get its value from a program: `command = "gh auth token --user me"`. Declare secrets with `sensitive = true` and give them to an `identity`. Add `secret.vars` and `.fabrk/` to `.gitignore`.

## Safety

- **Commands run as you.** They can read and change everything that you can. fabrk is not a sandbox. An `identity` separates environment variables, not access to files.
- **Who can edit the configuration can run commands with your tokens.** Keep it outside every `workdir`, so that no agent can change it.
- **Text reaches the agent.** In public repositories anybody can write a comment. Filter by author in the source or in `when`.
- Item values in commands may contain only letters, digits and `. _ : / # @ -`, and may not start with `#` or `-`. Everything else is in `FABRK_ITEM` as JSON.
- A source for GitHub must name an `org:`, `repo:` or `user:`, or it would search all of GitHub.

## Licence

[MIT](LICENSE)
