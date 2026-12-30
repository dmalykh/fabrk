# Configuration

All fields of fabrk, with examples. The fields that the drivers give are in [github.md](github.md), [linear.md](linear.md) and [manual.md](manual.md), and how a rule asks a person is in [channels.md](channels.md). Why things work as they do is in the [spec](spec.md).

- [A complete example](#a-complete-example)
- [Files](#files)
- [Top level](#top-level)
- [`variable`](#variable)
- [`identity`](#identity)
- [`trigger`](#trigger)
- [`rule`](#rule)
- [`channel`](#channel)
- [Expressions](#expressions)
- [What a command gets](#what-a-command-gets)
- [Old names](#old-names)
- [Recipes](#recipes)

## A complete example

Claude builds every issue with the label `ready`, and a second account reviews the PRs.

```hcl
max_parallel = 4

variable "writer_token" {
  sensitive = true
  command   = "gh auth token --user writer-bot"
}
variable "reviewer_token" {
  sensitive = true
  command   = "gh auth token --user reviewer-bot"
}

identity "writer" {
  env = { GH_TOKEN = var.writer_token }
}
identity "reviewer" {
  env = { GH_TOKEN = var.reviewer_token }
}

trigger "issues" {
  driver   = "github"
  query    = "org:my-org is:issue is:open"
  identity = identity.writer
  every    = "5m"
}
trigger "prs" {
  driver   = "github"
  query    = "org:my-org is:pr is:open draft:false author:writer-bot"
  reviewer = "reviewer-bot"
  identity = identity.writer
  every    = "2m"
}

rule "build" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = "~/work/my-org"
  run      = "claude -p 'Implement ${item.url} and open a PR that says Closes #${item.number}'"
  timeout  = "4h"

  when      = contains(item.labels, "ready") && length(item.blocked_by) == 0 && item.pr == "none"
  done_when = item.pr == "open"
}

rule "review" {
  trigger  = trigger.prs
  identity = identity.reviewer
  workdir  = "~/work/my-org"
  run      = "claude -p 'Review ${item.url} and post one GitHub review'"

  when     = item.needs_review
  key      = "${item.head_sha} ${item.last_reply_at}"
  settle   = "2m"
  max_runs = 6
}
```

## Files

A project is a directory. fabrk reads all `*.hcl` files directly in it as one configuration, in the order of their names. Blocks can be in any file.

| File | What it is |
|---|---|
| `*.hcl` | The configuration |
| `secret.vars` | Values of variables, optional. Mode 0600, not in git |
| `.fabrk/` | State, history and output of the runs. fabrk makes it. Not in git |

A saved change is used at once. A file with a mistake changes nothing until it is repaired. `fabrk validate` shows all mistakes with file and line.

Times are texts like `"90s"`, `"5m"` or `"1h30m"`.

## Top level

| Field | Default | Meaning |
|---|---|---|
| `max_parallel` | `3` | How many commands run at once, for all rules together. Interactive rules do not count |
| `retry_pauses` | `["1m", "5m", "15m"]` | How long to wait before a failed run starts again. The last one repeats |
| `close_after` | `"3m"` | How long a command may go on after `done_when` turned true |
| `max_usage_per_day` | no limit | How much all rules together may use in 24 hours, see [usage](#max_usage_per_day) |

```hcl
max_parallel = 6
retry_pauses = ["1m", "10m"]
close_after  = "10m"
```

## `variable`

A value to use as `var.<name>`.

| Field | Default | Meaning |
|---|---|---|
| `default` | none | The value when nothing else gives one |
| `command` | none | A command that prints the value. It runs each time the configuration is read, for at most 10 seconds, also for `fabrk validate` |
| `sensitive` | `false` | The value is hidden in all output and refused in commands, because other programs can see command lines |
| `description` | none | A note for people |

The first of these that has a value wins: `secret.vars`, the environment variable `FABRK_VAR_<name>`, `command`, `default`. A variable without any value is an error. `default` and `command` cannot use other variables.

```hcl
variable "org" {
  default = "my-org"
}

# From the keyring of gh: no token in a file.
variable "writer_token" {
  description = "Token of the bot that writes code"
  sensitive   = true
  command     = "gh auth token --user writer-bot"
}

# From secret.vars or FABRK_VAR_api_key.
variable "api_key" {
  sensitive = true
}
```

`secret.vars` has one value per line:

```hcl
api_key = "..."
```

## `identity`

Whose account a command uses: a named set of environment variables. Every trigger, every channel and every rule with a command names one.

| Field | Default | Meaning |
|---|---|---|
| `env` | none | Environment variables, names and texts |

```hcl
identity "writer" {
  env = {
    GH_TOKEN = var.writer_token
    LANG     = "C"
  }
}

# Your own login, with nothing added.
identity "me" {}
```

This is where secrets go. A command also gets the environment of fabrk itself, without any `FABRK_VAR_*`.

## `trigger`

Where items come from. Several rules can use one trigger, and it is polled once for all of them.

| Field | Required | Meaning |
|---|---|---|
| `identity` | yes | Whose account asks |
| `every` | yes | Time between two polls |
| `driver` | this or `command` | A built-in trigger: [`github`](github.md), [`linear`](linear.md), or [`manual`](manual.md) for tasks that you add by hand |
| `command` | this or `driver` | A command that prints the items as JSON. It runs in the project directory |
| `id` | with `command` | What identifies an item. Only one run per `id` works at a time, except for the entries of one `for_each`. A driver knows it |
| `type` | no | What kind of thing an item is, for the screen: a column and a filter. For example `"ticket"` or `item.kind`. Without it: the type that the driver gives |
| `parent` | no | The `id` of the item that this one belongs to, for example `item.parent_id`. The screen then shows it under that item. It may come from another trigger of the same configuration. Without it: the parent that the driver gives |
| `filter` | no | A condition on `item`. An item for which it is false does not exist for any rule, nor on the screen. Without it: all items |
| `name` | no | A short name for people, for example `"${item.repo}#${item.number}"`. It is only shown, never used to decide. Without it: the name that the driver gives, or else the `id` |

When an item has a field `url`, or its `id` is a link, `o` on the screen opens that page in the browser.

`filter` takes out what no rule may ever see. It counts as gone, so fabrk forgets it after two polls. For everything else use `when` in a rule, because the screen then says why the item waits.

A trigger gives the current state of its items, and nothing else. What happens with them is in the rules.

### With a driver

All other fields of the block are settings of the driver. For `github` these are `query`, `reviewer` and `project`, see [github.md](github.md). For `linear` it is `issues` or `projects`, see [linear.md](linear.md). `manual` has none.

```hcl
trigger "prs" {
  driver   = "github"
  query    = "repo:my-org/backend is:pr is:open"
  identity = identity.me
  every    = "2m"
}
```

### With a command

The command prints one JSON array, or one object after another. Every key of an object is a field of `item`.

```hcl
trigger "tickets" {
  id       = item.key
  command  = "./tickets.sh | jq '[.[] | {key, status, assignee}]'"
  identity = identity.me
  every    = "10m"
}
```

- It must print **all** items each time, and an item until its work is done. fabrk forgets an item that is missing in two polls in a row.
- It must fail with an exit code when something went wrong. fabrk then waits for the next poll and starts nothing. An error in any part of a pipe counts.
- A command with `gh` must name an `org:`, `repo:` or `user:`, or it would search all of GitHub.

## `rule`

What to do with an item. When several rules want the same item, the first one in the file wins.

| Field | Default | Meaning |
|---|---|---|
| `trigger` | required | Where the items come from, as `trigger.<name>` |
| `identity` | with `run` | Whose account the command uses, as `identity.<name>` |
| `workdir` | with `run` | The directory of the command. It must exist. `~` works, and a relative path starts at the project directory |
| `run` | this or `question` | The command, started with `bash -c` |
| `question` | this or `run` | A [text for a person](#question), instead of a command |
| `when` | `true` | Start only when this is true |
| `key` | the `id` | Which version of the item this is. Each version is handled once |
| `done_when` | none | The work is finished when this is true. Without it, when the command ends with exit code 0 |
| `settle` | `"0s"` | Start only when `key` has not changed for this long |
| `timeout` | `"1h"` | A longer run is stopped and counts as failed. Interactive rules have no timeout unless you set one |
| `retries` | `3` | How often a failed run starts again before the item is stuck |
| `max_runs` | no limit | How many finished runs an item gets from this rule. Then it is stuck |
| `max_runs_key` | none | The count of `max_runs` starts again when this text [changes](#retries-and-max_runs) |
| `once` | `false` | What is done stays done, also when the item comes back [later](#once) |
| `max_parallel` | `1` | How many commands of this rule run at once |
| `interactive` | `false` | A session with a person: no timeout by default, and not counted in the top-level `max_parallel` |
| `stop` | none | A command that ends the session, when stopping the process is not enough |
| `for_each` | none | A map, or a list of texts: the rule runs once for each entry, all at the same time |
| `ask` | none | Who gets the questions of this rule, as `channel.<name>`, and hears when it gives up. Without it they are only on the screen and in `fabrk answer` ([channels.md](channels.md)) |
| `result` | none | The [fields](#result) that the result of the command must have |
| `on_uncertain` | `"retry"` | What happens after a run that was [stopped or killed](#on_uncertain) in the middle of its work: `"retry"` or `"stuck"` |
| `max_usage_per_day` | no limit | How much the runs of this rule may [use](#max_usage_per_day) in 24 hours |

### `when`

```hcl
when = contains(item.labels, "ready") && length(item.blocked_by) == 0
```

The screen (`fabrk`, then `enter` on the item) shows which parts between `&&` are false, with the current values. So join separate conditions with `&&`.

When `when` turns false, fabrk forgets what it did for the item. Taking a label away and adding it again after the next poll starts the work again.

A command that already runs goes on when `when` turns false, and it gets no new data: `FABRK_ITEM` stays as it was at the start. Only `done_when`, `timeout` or its own end finish it.

### `key`

Without `key` a rule handles an item once. With it, once for each new value.

Once per commit:

```hcl
key = item.head_sha
```

Once per commit and once per new comment:

```hcl
key = "${item.head_sha} ${item.last_comment_id}"
```

A change that comes during a run starts nothing at that moment. When the run has ended, the new `key` starts one more run.

### `once`

fabrk forgets what it did for an item when `when` turns false, or when the item leaves its trigger for two polls. When it comes back, the work starts again. That is wrong for work that must happen only one time, such as a welcome message:

```hcl
once = true
```

Then fabrk remembers it for good: once for each item, or with `key` once for each version of it. `r` on the screen and `fabrk retry` still start it again. A new name for the rule makes fabrk forget everything.

### `done_when`

Use it when the end of the command does not say that the work is finished:

```hcl
done_when = item.pr == "open" || item.pr == "merged"
```

- `done_when` turns true while the command runs: fabrk waits `close_after`, then stops it.
- The command ends, but `done_when` is still false at the next poll: the run failed and starts again, whatever its exit code was.
- `done_when` is already true: nothing starts.

### `settle`

Three commits in one minute should give one review, not three:

```hcl
key    = item.head_sha
settle = "2m"
```

### `retries` and `max_runs`

`retries` is for runs that **fail**. They start again after the `retry_pauses`, and the count starts again with a new `key`.

`max_runs` is for runs that **succeed**, and stops loops where a reviewer and a writer never agree. Its count starts again only when the item leaves the trigger for at least two polls and comes back, or with a new `max_runs_key`.

```hcl
retries  = 1
max_runs = 6
```

In both cases the item is then stuck: the screen shows it, and nothing starts until `r` in the screen or `fabrk retry <item>`. With [`ask`](channels.md#when-a-rule-gives-up) the rule also tells a person, and then waits for the answer or `r`.

Without `ask` there is one more way out:

- After `retries`, a new `key` frees the item too.
- After `max_runs`, a new `key` does not, or the loop would never stop. Raise `max_runs`, set `max_runs_key`, or let the item leave the trigger for at least two polls.

`max_runs_key` is for a loop where a person can step in. Here the writer and the reviewer get six more rounds after every review by a person:

```hcl
max_runs     = 6
max_runs_key = item.last_person_review_at
```

It must not change by the work of the loop itself, or `max_runs` has no effect.

### `on_uncertain`

A run can end in the middle: by its `timeout`, by a signal (an exit code above 128), or because the computer went down. Nobody knows then how far the command came. By default this is a failure like any other, and the run starts again.

For work that must not happen twice, let a person look first:

```hcl
on_uncertain = "stuck"
```

The item is then stuck at once, without `retries`. A command that fails by itself, with an exit code up to 128, is still started again.

### `question`

For work that only a person can do. The item needs you while `when` is true:

```hcl
rule "close-epic" {
  trigger  = trigger.issues
  when     = item.sub_issues > 0 && item.open_sub_issues == 0
  question = "All sub-issues are closed: release if planned, then close the epic"
}
```

Such a rule runs nothing. So it has only `trigger`, `when`, `key`, `settle`, `for_each` and `ask`, and it does not hold back the other rules. More in [channels.md](channels.md#a-rule-that-only-asks).

### `max_parallel`

A rule runs one item at a time, unless it says more. The top-level `max_parallel` limits all rules together.

```hcl
max_parallel = 3
```

### `max_usage_per_day`

A limit for money, tokens or anything else that a command can count. The commands say what they used, and fabrk adds it up:

```hcl
max_usage_per_day = 50 # dollars, for all rules

rule "review" {
  # …
  max_usage_per_day = 10
  run               = "~/fabrk/review.sh"
}
```

In `review.sh`, as `usage` in the [status file](#the-status-file):

```bash
claude -p --output-format json "Review the PR …" > "$FABRK_OUTPUT"
jq '{usage: .total_cost_usd}' "$FABRK_OUTPUT" > "$FABRK_STATUS"
```

- When the runs of the last 24 hours reached the limit, nothing more starts, also not with `r`. The item says when it goes on. Commands that run are not stopped, so the sum can go a little over the limit.
- A run that does not say its usage, for example because it was killed, counts like an average run of its rule. So does a run that still works. The first runs of a rule have no average and count as 0.
- fabrk does not know the unit. All rules under one limit must use the same.
- In a rule with `for_each`, each entry has the limit for itself.

### `interactive` and `stop`

For a session where you talk to the agent. It stays open until `done_when` is true:

```hcl
rule "build" {
  trigger     = trigger.issues
  identity    = identity.writer
  workdir     = "~/work/my-org"
  interactive = true

  run  = "my-terminal open --name fabrk-${run.id} -- claude 'Implement ${item.url}'"
  stop = "my-terminal close fabrk-${run.id}"

  when      = contains(item.labels, "ready")
  done_when = item.pr == "open"
}
```

- The command in `run` must live as long as the session. One that opens a window and returns at once does not work.
- An interactive rule has no `timeout` unless you set one, so a long session is never taken for a finished one.
- For a long session without a person, keep `interactive = false` and set a long `timeout`, for example `"24h"`. It then counts for the top-level `max_parallel`.

### `for_each`

One rule, several commands at the same time for the same item:

```hcl
rule "test" {
  trigger  = trigger.prs
  identity = identity.me
  workdir  = "~/work/REPO"
  run      = "./test.sh ${each.value} ${item.head_sha}"
  key      = item.head_sha
  for_each = {
    linux = "ubuntu-24.04"
    mac   = "macos-15"
  }
}
```

- `each.key` is the name of the entry and `each.value` its value, which can also be a map: `each.value.image`. In a list of texts, both are the text. A name has only letters, digits, `_` and `-`.
- Each entry is a rule of its own, called `test[linux]` and `test[mac]` on the screen. It fails, starts again and gets stuck without the others, and `max_parallel` of the rule counts for each entry. The top-level `max_parallel` counts all of them, so it must be high enough.
- Other rules wait until no entry works on the item.
- `for_each` can use `var`, but not `item`. All entries have the same `identity`.

### `runs`

What the other rules did for the same item, for a rule that comes after them:

```hcl
rule "publish" {
  trigger  = trigger.prs
  identity = identity.me
  workdir  = "~/work/REPO"
  run      = "jq .test \"$FABRK_RUNS\" | ./publish.sh"
  key      = item.head_sha
  when     = alltrue([for run in runs.test : run.ok])
}
```

| Field | Meaning |
|---|---|
| `runs.<rule>.ok` | The rule finished its work |
| `runs.<rule>.ended` | It finished its work or gave up, because the item is stuck. So nothing starts by itself any more |
| `runs.<rule>.result` | What its command wrote to `FABRK_OUTPUT`, or else printed. JSON is read, so `runs.triage.result.route` works. Anything else is a text |

For a rule with `for_each` there is one more name, `runs.test.linux.ok`, or all of them in a `for`, as above.

- `runs` works in `when`, `done_when`, `run`, `stop`, `workdir` and `question`, and only for other rules with the same `trigger`.
- A condition about a `result` that does not exist yet is false, whatever it says. The screen shows `runs.triage is not finished`.
- It is about the `key` that the other rule has now. After a new commit, `runs.test.linux.ok` is false until the new commit was tested. Give both rules the same `key`, or the later one handles the item only once.
- When `when` of the other rule turns false, fabrk forgets what that rule did, and also its result.
- **In a command, read results from the file `$FABRK_RUNS`.** It has the same names as JSON, without the own rule. A result in `${...}` has the same limits as a value of an item.
- A result larger than 1 MB makes the run fail. fabrk keeps results only when a rule of the trigger uses `runs` or `FABRK_RUNS`; it does not look into scripts.

### `result`

A rule that others build on can say which fields its result has:

```hcl
rule "triage" {
  # …
  result = ["route", "question"]
}
```

- The result must be a JSON object with all of them. A value may be `null`. Otherwise the run failed, although its exit code is 0, and starts again. So one more line in the output, such as a warning, is found at once and not two rules later.
- `fabrk validate` finds a wrong name in the other rules, such as `runs.triage.result.rout`. A field that is only there sometimes needs `try(runs.triage.result.note, "")`.
- With `done_when`, the end of the command does not finish the work, so a wrong result is no failure there. The other rules then find no result.
- To keep the output clean, write the result to the file `$FABRK_OUTPUT`.

## `channel`

How a question of a rule reaches a person, and how the answer comes back. Without a channel, the question is only on the screen and in `fabrk answer`. [channels.md](channels.md) explains questions, the driver and the commands.

```hcl
channel "owner" {
  driver   = "github"
  identity = identity.writer
  owner    = "ann"
  label    = "needs-owner"
}

rule "build" {
  # …
  ask = channel.owner
}
```

| Field | Default | Meaning |
|---|---|---|
| `identity` | required | Whose account asks |
| `driver` | this or `send` | A built-in channel: [`github`](channels.md#the-github-driver). All other fields of the block are its settings |
| `send` | this or `driver` | A command that delivers one question. It runs in the project directory |
| `receive` | none | With `send`: a command that prints the answers. Without it, answers come only from the screen and `fabrk answer` |
| `every` | `"1m"` | Time between two looks for an answer, and between two tries after a failure |
| `remind_after` | none | When to [remind](channels.md#reminders) the person of a question without an answer: a list of times since it was sent, for example `["2h", "24h"]` |

## Expressions

| Name | Where | What |
|---|---|---|
| `item.<field>` | `id`, `when`, `done_when`, `key`, `run`, `stop`, `workdir`, `question`, `filter` | A field of the item |
| `run.id` | `run`, `stop`, `workdir` | 12 letters and digits, different for each run |
| `runs.<rule>` | `when`, `done_when`, `run`, `stop`, `workdir`, `question` | What [other rules](#runs) did for the item |
| `each.key`, `each.value` | everywhere in a rule with [`for_each`](#for_each) where `item` works | Its entry |
| `var.<name>` | everywhere, except inside a `variable` | A variable |

Operators are those of HCL: `==`, `!=`, `<`, `>`, `<=`, `>=`, `&&`, `||`, `!`, and `condition ? a : b`. A `for` makes a new list: `[for label in item.labels : lower(label)]`, or with a condition `[for run in runs.test : run if run.ok]`.

| Function | Example | Result |
|---|---|---|
| `contains` | `contains(["a", "b"], "a")` | `true` |
| `length` | `length(["a", "b"])` | `2` |
| `lookup` | `lookup({ a = "x" }, "b", "none")` | `"none"` |
| `values` | `values({ a = "x" })` | `["x"]` |
| `join` | `join("-", ["a", "b"])` | `"a-b"` |
| `split` | `split("/", "a/b")` | `["a", "b"]` |
| `lower` | `lower("ABC")` | `"abc"` |
| `upper` | `upper("abc")` | `"ABC"` |
| `replace` | `replace("a b", " ", "-")` | `"a-b"` |
| `regex` | `regex("[0-9]+", "PR 42")` | `"42"`. An error when nothing matches |
| `coalesce` | `coalesce(null, "x")` | `"x"` |
| `try` | `try({ a = "x" }.b, "none")` | `"none"`, because the first one is an error |
| `alltrue` | `alltrue([true, false])` | `false`. `true` for an empty list |
| `anytrue` | `anytrue([true, false])` | `true` |
| `can` | `can(regex("^fix", "feat: x"))` | `false`, because `regex` is an error |

A field that an item does not have is an error, and the screen shows it. Use `try(item.milestone, "")` for a field that is sometimes missing.

**Values in commands.** An item value in `run`, `stop` or `workdir` may contain only letters, digits and `. _ : / # @ -`, and may not start with `#` or `-`. So the title of an issue can never become a command. Read such texts from `FABRK_ITEM`.

## What a command gets

| Variable | Content |
|---|---|
| `FABRK_ITEM` | The whole item as JSON |
| `FABRK_RUN_ID` | The same as `run.id` |
| `FABRK_RULE` | Name of the rule, with `for_each` like `test[linux]` |
| `FABRK_RUNS` | A file with what the other rules did, as JSON. Only when a rule of the trigger uses [`runs`](#runs) |
| `FABRK_QUESTION` | A file for a [question to a person](channels.md). When the command writes one, the rule waits for the answer and then runs again |
| `FABRK_ANSWERS` | A file with the answers that the item got so far, as JSON. `[]` when there are none |
| `FABRK_OUTPUT` | A file for the result. The screen shows it after the run, or stdout and stderr when the command did not write it |
| `FABRK_STATUS` | A file for what the command [says about its run](#the-status-file) |
| `FABRK_SESSION` | The `session` that an earlier run about this item named there. Empty when there is none |

```hcl
run = "jq -r .title <<<\"$FABRK_ITEM\" > \"$FABRK_OUTPUT\""
```

A dollar sign before a name, as here, is for the shell. `${...}` is for fabrk. To give `${...}` to the shell, write `$${...}`.

### The status file

A command can write one JSON object to `$FABRK_STATUS`, and change it as often as it wants. Everything in it is optional:

```json
{ "progress": "step 3 of 5", "session": "0b1c…", "usage": 1.25 }
```

| Field | Meaning |
|---|---|
| `progress` | What the command does now. The screen shows it while the run goes on |
| `session` | A name for the next run. The rule gets it in `FABRK_SESSION` when it runs again for this item, until the work is finished |
| `usage` | What the whole run used until now, for [`max_usage_per_day`](#max_usage_per_day). A number, 0 or more |
| `not_ready` | Why the work cannot begin yet. The end of the run is then no failure and no finished work, whatever its exit code is |

The last version that is correct JSON counts, so nothing is lost while the command writes. fabrk ignores other fields. The file may have 16 KB.

**Not ready.** Use it when the item itself is not good enough, for example an issue without a design:

```bash
jq -n '{not_ready: "the issue has no acceptance criteria"}' > "$FABRK_STATUS"
```

The screen shows the reason. The item starts again when its trigger shows a change in it, or else after 1 hour, then 2, 4, 8 and at most 24 hours. It needs no `retries` and does not count for `max_runs`. A change that the run itself made, such as a comment, starts nothing. For something that a person must decide, use [`FABRK_QUESTION`](channels.md) instead: that waits for an answer.

**Session.** An agent that was stopped by a timeout can go on where it was:

```bash
session="${FABRK_SESSION:-$(uuidgen)}"
jq -n --arg session "$session" '{$session}' > "$FABRK_STATUS"
if [ -n "$FABRK_SESSION" ]; then
  claude -p --resume "$session" "Go on with the work"
else
  claude -p --session-id "$session" "Implement the issue …"
fi
```

fabrk does not look at what it means. When the agent does not know the session any more, the command must begin a new one.

## Old names

fabrk says what to write instead when it finds one of these.

| Before | Now |
|---|---|
| `source "x"`, `source = source.x` | `trigger "x"`, `trigger = trigger.x` |
| `attention`, `attention_text` in a source | A rule with that `when` and a [`question`](#question) |
| `question_label`, `questions`, `owner` in a source | A [`channel`](#channel), and `ask` in the rule |
| `on_stuck` | `ask` in the rule |

## Recipes

**Stop an item with a label.** Leave it out in the query. When a person removes the label, the item comes back and all counts start again.

```hcl
trigger "prs" {
  driver   = "github"
  query    = "org:my-org is:pr is:open -label:needs-human"
  identity = identity.writer
  every    = "2m"
}
```

**Tell a person when something is stuck,** and start again after the answer. This needs a [`channel`](#channel):

```hcl
rule "build" {
  # …
  ask = channel.owner
}
```

**Tell a person what only a person can do,** such as an issue that waits for a design:

```hcl
rule "design" {
  trigger  = trigger.issues
  when     = contains(item.labels, "needs-design")
  question = "Add a design to ${item.url}, then take the label away"
}
```

**Start from a board** instead of a label. The trigger needs `project`, the number of the board:

```hcl
when = item.status == "In Progress" && contains(item.assignees, "writer-bot")
```

**Merge when everything is right.** `--match-head-commit` refuses when a new commit came in the meantime.

```hcl
rule "merge" {
  trigger  = trigger.prs
  identity = identity.reviewer
  workdir  = "~/work/my-org"
  run      = "gh pr merge ${item.url} --squash --match-head-commit ${item.head_sha}"
  key      = item.head_sha
  when     = item.approved && item.unanswered == 0 && item.ci == "SUCCESS" && item.mergeable == "MERGEABLE"
}
```

**Work on something that is in no trigger.** Add it by hand with `fabrk task "Fix the login"` or `n` on the screen. The [`manual`](manual.md) driver gives it to a rule:

```hcl
trigger "tasks" {
  driver   = "manual"
  identity = identity.writer
  every    = "1h"
}

rule "do-task" {
  trigger  = trigger.tasks
  identity = identity.writer
  workdir  = "~/work/my-org/backend"
  run      = <<-EOT
    claude -p "Do this task and open a PR: $(jq -r .title <<<"$FABRK_ITEM")"
  EOT
}
```

**Keep off an item that somebody else works on.** The lock of fabrk covers only its own commands on this computer. So let the other tool or person leave a sign on the item, and check it in `when`:

```hcl
when = item.needs_review && !contains(item.labels, "in-review-by-hand")
```

**Send a report every morning.** `fabrk report` says what waits for a person, what is stuck, what runs and what ended in the last 24 hours. It reads only the files of fabrk, so cron can call it:

```bash
fabrk report --json --since 24h | jq -r '
  .projects[] | "\(.name): \(.questions | length) questions, \(.stuck | length) stuck, \(.ended | length) ended",
  (.questions[] | "- \(.name) \(.url) \(.text)")'
```

A project has `questions`, `stuck`, `running`, `skipped` and `ended`, always as lists. Every entry has `item` (the id), `name`, `url`, `rule`, `time` and `text`; a question also has the `id` for `fabrk answer`, and `ended` has the number of `runs`. To see what is ready for you, such as a merge, write a rule with a [`question`](#question): it is then in the report too.

**Run commands in a sandbox.** Put it into a variable in front of the command. [The sandbox example](../examples/sandbox) does it with Docker:

```hcl
rule "review" {
  # …
  run  = "${var.sandbox} claude -p 'Review ${item.url}'"
  stop = "docker kill fabrk-${run.id}"
}
```

**Leave out some repos:**

```hcl
when = item.ci == "FAILURE" && !contains(["docs", "website"], item.repo)
```
