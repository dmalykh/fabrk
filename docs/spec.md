# fabrk: spec

Status: step 1 and the screen are built, 2026-12-24. It replaces `docs/fabrk-spec.md` in the chris repo.
Details marked **[detail]** were filled in while writing and were not discussed.

## 1. What it is

fabrk is a small Go command-line program. It polls a trigger for items, checks a condition for each item, and runs a command. Everything is configured in HCL.

```
trigger (gives items) -> when (condition) -> run (a command)
```

fabrk only runs commands. The engine, the configuration and the runner have no knowledge of GitHub, Linear, Claude, Herdr, epics or merging: those names appear only in HCL and in the commands it calls. What a service like GitHub or Linear needs is in a driver, one package behind one interface (3.2). A driver knows its service, never somebody's repos, labels or tools. The one exception outside a driver is a safety check on `gh` commands (section 8).

The work is done in three steps:

1. fabrk itself, with an example that works with plain `claude -p` and `gh`.
2. The my-org config. It replaces `watch.py` for my-org.
3. The other-org config.

The rules of steps 2 and 3 are decided before each step. They live in private repos, not here.

## 2. Example: from an issue to a merged PR

The writer builds an issue in an open session, the reviewer reviews the PR, the writer fixes comments and CI, a person merges. The skill names are examples.

```hcl
max_parallel = 3

variable "writer_token" {
  sensitive = true
  command   = "gh auth token --user writer-bot"
}
variable "reviewer_token" {
  sensitive = true
  command   = "gh auth token --user reviewer-bot"
}

identity "writer" {
  env = {
    GH_TOKEN = var.writer_token
  }
}
identity "reviewer" {
  env = {
    GH_TOKEN = var.reviewer_token
  }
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

# The writer builds the issue in a terminal you can talk to.
# The session is closed when the PR is ready for review.
rule "implement" {
  trigger     = trigger.issues
  identity    = identity.writer
  workdir     = "~/work/my-org"
  interactive = true

  when      = contains(item.labels, "ready") && length(item.blocked_by) == 0
  done_when = item.pr == "open" || item.pr == "merged"

  run  = "hc run --name fabrk-${run.id} --timeout 604800 -- claude '/chris:do ${item.url}'"
  stop = "hc kill fabrk-${run.id}"
}

# The reviewer reviews new code once. "Update branch" is not new code.
rule "review" {
  trigger  = trigger.prs
  identity = identity.reviewer
  workdir  = "~/work/my-org"
  run      = "claude -p '/chris:review-pr ${item.url}'"

  when     = item.needs_review
  key      = "${item.head_sha} ${item.last_reply_at}"
  settle   = "2m"
  max_runs = 6
}

# The writer answers and fixes comments, from anyone.
rule "answer-review" {
  trigger  = trigger.prs
  identity = identity.writer
  workdir  = "~/work/my-org"
  run      = "claude -p '/chris:check-pr ${item.url}'"

  when     = item.unanswered > 0
  key      = item.last_comment_id
  settle   = "2m"
  max_runs = 6
}

# The writer fixes red CI. Comments come first, because this rule is below answer-review.
rule "fix-ci" {
  trigger  = trigger.prs
  identity = identity.writer
  workdir  = "~/work/my-org"
  run      = "claude -p '/chris:check-pr ${item.url}'"

  when     = item.ci == "FAILURE"
  key      = item.head_sha
  max_runs = 3
}

# After somebody merged the PR. No Claude needed.
rule "close-issue" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = "~/work/my-org"
  run      = "gh issue close ${item.url}"

  when = item.pr == "merged"
}
```

The fields come from the `github` driver; [github.md](github.md) explains them.

What happens to issue #50 and its PR #80:

| # | On GitHub | Rule that starts | `key` |
|---|---|---|---|
| 1 | #50 gets the label `ready` | `implement` opens a session. It may ask you questions for as long as needed | #50 |
| 2 | The writer opens #80 as a draft, then marks it ready | none for #50: `done_when` is true, so the session is closed | |
| 3 | #80 has commit A and no review | `review`: leaves comments | A |
| 4 | 2 comments wait | `answer-review`: fixes, replies, pushes commit B | comment 2 |
| 5 | B is not reviewed | `review`: leaves a comment again | B |
| 6 | 1 comment waits | `answer-review`: fixes, replies, pushes commit C | comment 3 |
| 7 | C is not reviewed | `review`: approves | C |
| 8 | CI is red on C | `fix-ci`: pushes commit D | C |
| 9 | D is not reviewed | `review`: approves again | D |
| 10 | CI is green, nothing waits | none: the PR waits for a person | |
| 11 | Somebody merges #80 | `close-issue` closes #50 | #50 |

- **Step 9 is added on purpose.** The CI fix is new code, so the reviewer sees it before anybody merges.
- **"Update branch" does not start a review.** GitHub makes that merge commit itself, so the driver can recognise it: two parents, made on the web, committer `noreply@github.com`. One gap: conflicts solved in GitHub's web editor probably look the same (not tested). A merge made by hand or by an agent does start a review, because it can hide changes from solving a conflict. So does "Update with rebase", because it replaces every commit. CI runs again in all cases, and `fix-ci` looks at the new commit.
- **Red CI earlier.** If CI is already red in step 3 or 4, nothing special happens: the lock allows one run at a time, and `review` and `answer-review` come first in the file.
- **Step 11 and `Closes #50`.** The PR body says `Closes #50`, because that link is how `item.pr` finds the PR. By default GitHub then closes the issue itself on merge, so the issue leaves the trigger and `close-issue` has nothing to do. The rule matters when auto-close is turned off in the repo settings.
- **A reply without a commit** starts `review` again only when the reviewer had requested changes, so that the reviewer can accept the reason. After an approval it does not.

## 3. Configuration

A project is a directory. All `*.hcl` files directly in it are read together as one configuration. References are written without quotes (`trigger.prs`, `identity.writer`), so `fabrk validate` can report a wrong name with file and line.

### 3.1 Top level

| Attribute | Default | Meaning |
|---|---|---|
| `max_parallel` | 3 | Runs at once in this config. Interactive rules are not counted |
| `retry_pauses` | `["1m", "5m", "15m"]` | Waits before a failed run is started again; the last one repeats (4.4) |
| `close_after` | `"3m"` | Time between `done_when` turning true and closing the session (4.3) |

### 3.2 `trigger`

| Attribute | Required | Meaning |
|---|---|---|
| `name` | no | A short name of an item, only for people (7.1) |
| `filter` | no | A condition on the item. One that does not match does not exist for fabrk |
| `parent` | no | The `id` of the item above this one. Only for the screen (7.2). The `github` driver gives the parent of an issue, and the issue that a PR closes. The `linear` driver gives the parent of an issue, or else its project |
| `type` | no | What kind of thing an item is, only for people (7.2). The `github` driver gives `pr` or `issue`, the `linear` driver `issue` or `project` |
| `id` | with `command` | What identifies an item. The lock is named after it. A driver knows it |
| `identity` | yes | Environment for the command |
| `every` | yes | Time between polls, for example `"2m"` |
| `command` | this or `driver` | Runs in the config directory and prints the items as JSON: one array, or one object per line |
| `driver` | this or `command` | A trigger that is built in. All other attributes of the block are its settings. There are three: [`github`](github.md), [`linear`](linear.md), and [`manual`](manual.md) for tasks that a person adds |

- Several rules can use one trigger. It is polled once for all of them. This matters: a GraphQL query for 50 PRs with CI, reviews and threads cost 27 of the 5,000 points an account has per hour.
- The fields of `item` are whatever the command prints. The fields of a driver are in its own document.
- **A trigger only starts rules.** It gives the current state of its items, and `filter` can leave some out. It says nothing about who works on them or who is asked: that is in the rules and channels. A mistake in `filter` counts as a failed poll, because without the item fabrk would forget what it did.
- A failed poll means "unknown", never "no items". Nothing starts from that trigger until a poll works again.
- A command with a pipe fails when any part of it fails (`pipefail`). Otherwise a lost connection could look like "no items".
- The trigger must print all matching items, and must keep printing an item until its work is done.

### 3.3 `rule`

| Attribute | Required | Default | Meaning |
|---|---|---|---|
| `trigger` | yes | | Where items come from |
| `identity` | with `run` | | Environment for the session |
| `workdir` | with `run` | | Directory of the command. It must exist; fabrk never creates or clones anything |
| `run` | this or `question` | | The command, started with `bash -c` |
| `question` | this or `run` | | A text for a person, instead of a command (4.8) |
| `when` | | `true` | Condition on the item |
| `key` | | the item's `id` | Which version of the item this is (4.2) |
| `settle` | | `"0s"` | Start only when the `key` has not changed for this long |
| `timeout` | | `"1h"`, none if interactive | A longer run is stopped and counts as failed |
| `retries` | | 3 | New starts after a run that did not end normally (4.4) |
| `on_uncertain` | | `"retry"` | `"stuck"`: a run that was killed or timed out is not started again by itself (4.4) |
| `max_runs` | | no limit | Finished runs per item for this rule, against endless review loops (4.4) |
| `max_runs_key` | | none | The count of `max_runs` starts again when this text changes (4.4) |
| `once` | | `false` | What is done is never forgotten (4.3) |
| `max_parallel` | | 1 | Runs of this rule at once |
| `done_when` | | none | Condition on the item that says the work is finished (4.3) |
| `stop` | | none | Command that ends the session, when stopping the `run` process is not enough |
| `interactive` | | `false` | Not counted in the total `max_parallel`, and no default timeout |
| `for_each` | | none | A map or a list of texts: one run per entry, at the same time (4.6) |
| `result` | | none | Names of the fields that its result must have; without them a run with exit code 0 failed (4.6) |
| `ask` | | none | Which `channel` brings its questions to a person (4.7), also when it gave up (4.4) |

`when`, `key`, `done_when`, `run`, `stop`, `workdir` and `question` can use `item`, `run.id` (where a run exists), `each`, `runs` (not in `key`), `var` and the common HCL functions such as `contains`, `lookup` and `length`. `run.id` is 12 characters, lowercase letters and digits, so it fits in terminal names **[detail]**.

### 3.4 `identity`

An identity is a named set of environment variables. Everything in it reaches the session.

Every rule and trigger names one, so it is always visible whose account is used. A person who wants their own login writes `identity "me" {}`.

### 3.5 `variable` and secrets

- A value comes from `secret.vars` in the project directory (`name = "value"` lines) or from the environment as `FABRK_VAR_<name>`. `secret.vars` wins **[detail]**.
- `command` in a variable gets the value from a program, for example a token from a keyring: `command = "gh auth token --user me"`. It runs in the project directory each time the configuration is read, also for `fabrk validate`. A value from `secret.vars` or the environment comes first, and the command does not run then. An error never shows its output.
- A variable without a value, a `command` or a `default` is an error at start. So is a name in `secret.vars` that is not declared.
- fabrk refuses to start when group or others can read `secret.vars`.
- A `sensitive` variable is masked in all output, and is refused inside any command, because command lines are visible to other programs.
- A run gets fabrk's own environment, without any `FABRK_VAR_*`, plus the variables of its own identity.

### 3.6 Changes while fabrk runs

fabrk watches the project directory. When a `*.hcl` file or `secret.vars` is saved, added or removed, it reads the whole configuration again. No restart is needed.

- **A mistake changes nothing.** The new configuration is used only when all of it is correct. Until then fabrk goes on with the last correct one and shows the error with file and line. Only at start is an error a reason to stop.
- **It waits half a second after the last change [detail]**, so several files saved together are one change.
- **All triggers are polled at once after a change.** A poll that was started before the change is ignored.
- **A run that is already going** keeps its command, environment, `timeout` and `stop`. `done_when` and `close_after` come from the new configuration.
- **A removed rule** starts nothing new. Its run goes on until the command exits or its `timeout` is over. An interactive session of a removed rule has to be closed by hand.
- **State belongs to the name of a rule.** A renamed rule is a new rule: it handles again every item whose `when` is true. A changed `key` expression has the same effect. `fabrk plan` shows this before you save it in the real directory, if you try it in a copy that includes `.fabrk/`.
- Other files, such as a script, are read by the trigger command itself, so a change counts from the next poll.

## 4. How a run works

### 4.1 The lock: one run per item

Before a command starts, fabrk takes a lock file named after the item's `id` (hashed) in `~/.fabrk/locks`. Any rule that wants the same `id` skips the item while it is taken. This holds for all rules, and for all configs on the same computer. When several rules match one item, the first rule in file order wins **[detail]**.

A small wrapper process holds the lock while the command runs. When the command exits, the wrapper writes the exit code and releases the lock. When fabrk stops a run, the wrapper keeps the lock until every process of the command ended, and kills what is left after 10 seconds. If the wrapper is killed, the operating system releases it. fabrk then finds no exit code, stops what is left of the run, runs its `stop` command, and treats it as not ended normally.

The entries of one `for_each` are the only runs that may share an item (4.6).

The lock cannot protect two people on two computers. Their queries should differ, for example by author or assignee.

### 4.2 The key: do not repeat finished work

`id` says which item it is. `key` says which version of it a rule has handled.

- After a run ends normally, its `key` is done for this rule and item.
- fabrk decides about an item again only from a poll that started after its last run ended.
- fabrk forgets what is done when `when` is false, or when two good polls in a row do not have the item. One is not enough, because an answer in pages can miss an item that moves while it is read. So removing a label that `when` checks and adding it back after the next poll runs the work again; a label in the query must be away for two polls. A rule with `once` keeps what is done for good, for work that must not happen twice.

| What happens | Result |
|---|---|
| Three comments arrive before a poll | One item with one `key`: one run handles all three |
| A comment arrives during a run | Nothing starts. After the run, a new `key` starts one more run |
| The agent already answered that comment | `when` is false, nothing starts |

The trigger should leave out comments written by the agent itself, or the agent will answer itself.

### 4.3 When a run ends

| Rule | The run is finished when |
|---|---|
| Without `done_when` | The command exits with code 0 |
| With `done_when` | `done_when` is true for the item. fabrk waits `close_after` so that the session can finish writing, runs `stop`, and stops the process if it is still there |

An open session whose item leaves the trigger is not closed, because a person may still use it. It does not count for the rule's `max_parallel` any more, and the screen still shows it.

With `done_when`, a command that exits while the condition is still false did not finish, whatever its exit code was. This covers a session that was closed by accident. A rule whose `done_when` is already true does not start.

The command must live as long as the work. `claude -p` does. A command that opens a terminal and returns at once does not.

### 4.4 Failures and stuck items

A run that did not end normally (non-zero exit, killed, timeout, or `done_when` still false) is started again after the `retry_pauses`: 1, 5 and 15 minutes. After `retries` new starts the item is stuck for this rule: the screen shows it, and nothing starts. It is free again when the `key` changes or `when` turns false.

A rule with `ask` also asks a person through its channel: what failed, and that an answer starts the item again. Then only an answer, `r`, `done_when` or a week without the item ends it, not `key` or `when`. The channel can change both with its comment or label, and the rule would fail and ask again for ever. The other rules go on. The next run gets the answer in `FABRK_ANSWERS`.

Reaching `max_runs` also makes the item stuck. That count starts again only when the item leaves the trigger for at least two polls and comes back, for example a PR that is made a draft and then ready again **[detail]**. A normal `when` change must not reset it, or a review loop would never be stopped. A new `max_runs_key` resets it too, for example after a review by a person. The question of the stuck item is then withdrawn.

**Killed in the middle.** After a timeout, a signal or a lost wrapper nobody knows how far the command came. With `on_uncertain = "stuck"` such an item waits for a person, without any retry. With `done_when` the next poll decides first.

**Not ready.** A command that finds its item not ready says so in the status file. That is no failure. The item starts again after 1, 2, 4 … 24 hours, or when it changes. The first poll after the run is what "changes" is measured against, because the run itself often changes the item. Between two such starts there is at least the first of the `retry_pauses`.

**Usage.** A run can say what it used, in a unit that only the configuration knows. `max_usage_per_day` limits the sum of the last 24 hours, for a rule and for all. It is a sliding window, so there is no moment when everything starts at once. A run that says nothing counts like an average one of its rule, or a killed run would be free.

**What a person can change.** These are saved in the state, so a restart keeps them.

- **Retry** starts an item again, with an optional note that the command reads like an answer.
- **Done** marks the current version of an item as finished for the rules that want it now. It does not count for `max_runs`. For all items, fabrk repeats it until no rule would start anything, because the end of one rule can start the next one. Items that are stuck or have a question stay as they are, since nothing starts for them by itself.
- **Skip** takes an item away from all rules, stops its command and closes its questions. It is about the `id`, so the item stays skipped when it leaves the trigger and comes back. A run that was stopped by it is no failure.
- **Pause** lets a project start nothing, also not with `r`. Polls, questions and running commands go on.

### 4.5 Restart, sleep, lost connection

- Ctrl+C or a crash of fabrk does not touch running commands. The next start finds them by their run folders and locks, and does not start them twice.
- After sleep the loop goes on, and polls that are due run at once. Times use the wall clock.
- Without a connection polls fail, so nothing new starts. A run that dies because of it is started again as in 4.4.
- A changed config is loaded without a restart (3.6).

### 4.6 Several runs for one item, and rules that use results

`for_each` and `runs` are for flows such as: a triage, the same question to three models, and one that compares the answers. fabrk itself knows nothing about models or votes.

- **An entry of `for_each` is a rule of its own** with the name `ask[claude]`. So retries, stuck items, history and the screen need nothing special. Entries of the same `for_each` hold the lock of the item together, as a shared lock, and each has a second lock of its own that says if it still runs. Every other rule and every other configuration stays out until the last one ended.
- **`runs.<rule>` is the outcome for the current `key` of the other rule**, so nothing starts from the result of an old commit.
- **A result that does not exist yet is unknown**, as in Terraform. A condition with it is false, not a mistake. Otherwise every item would show a mistake until its first run ended.
- **`ended` is also true for a rule that gave up.** So one broken command does not hold up a flow that can go on without it.
- **Results are in `state.json`**, because run folders are deleted after 30 days, and only when a rule of the trigger uses them. A command gets them in a file, because free text must not get into a command line, and an environment variable has a limit.
- A rule sees only rules of the same trigger: an item of another trigger is another item.

### 4.7 A question to a person

A trigger only says what work exists. How to reach a person is a matter of its own, because a trigger can be a webhook or a file, where nobody reads comments. So a run can end with a question, and a `channel` brings it to a person. [channels.md](channels.md) explains both.

- **A run asks** by writing to the file in `FABRK_QUESTION` and ending by itself. It did not fail and did not finish, so it counts neither for `retries` nor for `max_runs`.
- **fabrk holds the item**, not a label. The rule that asked and all others wait, whatever `when` and `key` say. Otherwise the comment or the label of the channel could change them and start a paid run that asks the same again.
- **It ends** with the first answer, with `r`, when `done_when` turns true, or when the item was away for a week. Two polls are not enough here, because a label can take an item out of a query.
- **The next run** gets all questions and answers in the file in `FABRK_ANSWERS`. They are kept until the work is finished, also while `when` is false.
- **Reminders** (`remind_after` of the channel) are counted from the delivery, and saved once sent. Several that became due together are one.
- **A channel** is a driver or two commands, and only delivers. The question is in `state.json`, so it survives a restart, and it can always be answered on the screen or with `fabrk answer`.
- **After a crash** at the wrong moment a question is sent again with the same id. The `github` driver finds its own comment by this id and writes no second one.

### 4.8 A rule that only asks

Some work is for a person, and fabrk only has to say so: close this epic, add a design. A rule with `question` instead of `run` does that.

- **The question is open while `when` is true** and goes away by itself when it turns false. An answer ends it for the current `key`.
- **It runs nothing**, so it needs no `identity` and no `workdir`, costs nothing and takes no slot. It holds back no other rule.
- **It is a rule**, so `for_each`, `settle`, the history and `runs.<rule>.ok` work as for others. The trigger needs no words for it.
- **A channel gets one question about an item at a time.** The next one follows after the answer, or nobody could say which one a comment answers.

## 5. Output of a run

Every run keeps its output, so that a person, a dashboard or a later step can read it.

- `stdout` and `stderr` are saved in separate files. With `claude -p --output-format json`, `stdout` is JSON.
- An interactive session has no useful `stdout`. Any command can instead write its result to the file named in `FABRK_OUTPUT`.
- The screen shows the result: the `FABRK_OUTPUT` file if it was written, otherwise `stdout` and `stderr`.

Another rule of the same trigger can use the result (4.6).

## 6. Environment of a run

| Variable | Content |
|---|---|
| `FABRK_ITEM` | The whole item as JSON. The safe way to read titles and other free text |
| `FABRK_RUN_ID` | `run.id` |
| `FABRK_RULE` | Name of the rule |
| `FABRK_OUTPUT` | File for the result (section 5) |
| `FABRK_QUESTION` | File for a question to a person (4.7) |
| `FABRK_STATUS` | File for what the command says about its run, as JSON: `progress`, `session`, `usage`, `not_ready` |
| `FABRK_SESSION` | The last `session` that a run of the rule about the item named, until the work is finished |
| `FABRK_ANSWERS` | File with the questions and answers so far (4.7) |
| `FABRK_RUNS` | File with the outcomes of the other rules (4.6), only when a rule of the trigger uses them |

## 7. Commands and files

| Command | What it does |
|---|---|
| `fabrk` | The screen (7.2). When the output is not a terminal, it prints the help |
| `fabrk add <dir>...` | Remembers project directories in `~/.fabrk/dirs.json`. `--dir <dir>` works too. A directory without `*.hcl` files is refused; one that is already there is fine |
| `fabrk remove <dir>...` | Forgets them. Touches nothing in the directory **[detail]** |
| `fabrk validate [dir...]` | Reads the config, the variables and the references, and prints the flow: each trigger with its rules. Starts nothing |
| `fabrk plan [dir...]` | Polls once and prints what would start and why. Starts nothing |
| `fabrk task "<text>"` | Adds a task to a trigger with the driver `manual`, and asks a running service to look at once. `--dir` and `--trigger` are needed when several triggers take tasks |
| `fabrk task remove <id>` | Takes a task out. Its command goes on when it runs |
| `fabrk report [dir...]` | Prints what waits for a person, what is stuck, runs, is skipped, and what ended since `--since` (24 hours). `--json` for scripts. It only reads files, so it needs no running service |
| `fabrk answer` | Prints the open questions of the added directories (4.7) |
| `fabrk answer <id> "<text>"` | Answers one. Without a running service the answer counts when it starts |
| `fabrk retry <item>` | Starts an item again (4.4). `--note` for its command, `--rule` for another rule than the one on the screen |
| `fabrk done <item>`, `fabrk done --all <dir>...` | Marks work as done without a run (4.4). Without a running service it polls once itself |
| `fabrk skip <item>`, `fabrk unskip <item>` | Takes an item away from all rules, and back (4.4) |
| `fabrk pause [dir...]`, `fabrk resume [dir...]` | Starts nothing new in a project, and goes on (4.4) |
| `fabrk poll [dir...]` | Asks a running service to poll all triggers now |
| `fabrk start` | Starts the service in the background, for all added directories. Only one works at a time. Its log is `~/.fabrk/service.log`, started anew above 10 MB. When the service does not start, the error is printed |
| `fabrk start --foreground` | The service in this terminal until Ctrl+C, with its log there. For launchd, systemd and Docker |
| `fabrk stop` | Stops the service, also one in another terminal. Running commands go on. Only a process that holds the lock is ever stopped |
| `fabrk version` | Prints the version, and the newest release when it is newer. Without a connection it still prints the version |

Without `[dir...]` a command works on all added directories, from anywhere. The current directory is never used by itself; `fabrk validate .` names it.

Version 0.1 had `run`, `ps`, `output`, `check` and `dry`. They print an error that names the new command.

A running service notices `add` and `remove` within a second or two. With nothing added it waits. A directory with a problem is shown and tried again every 5 seconds, and the others go on. After `remove`, commands that already run go on.

After an upgrade the service goes over to the new version by itself, within a few seconds. It is the same process with the same environment and log, and running commands go on. A new program that does not work is not used: the old one goes on, and `:dirs` says so. `:dirs` also says when the program is gone, and when the service cannot use its own files in a directory. Without this, a service whose program was deleted keeps running on macOS, but after a while it may no longer use folders like Documents.

```
<project>/
  *.hcl
  secret.vars          # mode 0600, not in git
  .fabrk/              # not in git
    state.json         # done keys, retries, counts
    events.jsonl       # history: seen, gone, reason changed, start, end, stuck, reload
    report.json        # the last picture of the loop, for the screen
    requests/          # `r` in the screen, new tasks and answers, until the loop takes them
    tasks/<trigger>/   # one file per task that a person added
    runs/<run-id>/
      run.json         # rule, item, id, key, command, start time
      stdout  stderr  output  exit  stop
      runs.json        # what the other rules did, for the command
      question         # what the command asks a person
      answers.json     # what a person answered before, for the command
~/.fabrk/
  dirs.json            # the added directories
  service.log          # of `fabrk start`
  problems.json        # why the service cannot work on a directory, for the screen
  service.lock         # only one service, and which process it is
  locks/               # shared by all configs on this computer
```

Files in `.fabrk/` are readable only by their owner. Folders of finished runs are deleted after 30 days **[detail]**. If `.fabrk/` is deleted, items whose `when` is still true run again.

### 7.1 What is going on

For every item that a trigger prints, fabrk can say what happens with it, why, and what it waits for. Items that no rule wants are shown too: they are the ones people wonder about.

- **The reason is exact.** When `when` is false, fabrk shows the parts between `&&` that are false, as written in the HCL, with the current values of the item. No extra configuration is needed.
- A running item with `done_when` shows what is still missing in the same way.
- An item that is locked by another config shows which directory, rule and run hold it.
- The loop saves the picture in `.fabrk/report.json`, and the screen only reads that file. So it needs no poll, and also works after the service stopped.

**The log** has only what happens, one line each:

```
18:09:40  my-org  · trigger   issues                117 items: 1 starting, 116 waiting
18:09:40  my-org  ▶ start     product#174           implement  as writer, run k3m9x2p7q4ab
18:32:20  my-org  ✓ end       product#174           implement  22m40s
18:32:57  my-org  + new       backend#71
18:32:57  my-org  … settling  backend#71            review    settles until 18:34:57
18:40:48  my-org  ✗ failed    backend#71            review    exit 1 after 1m34s, run l6wuypunp7mm
```

- The first poll of a trigger is one line with counts. After that, each new item has a line.
- **Queued** means that the conditions are true and the item starts by itself: when a slot is free, or at the time of a retry. **Settling** means the same, but the item starts when the `settle` time of the rule is over. **Waiting** means that a condition is false. The log does not say why an item waits; the screen and the history do.
- An item is shown with its name (`name` of the trigger, or what the driver gives), or else with its `id`.
- A project in a folder called `.fabrk` has the name of the parent folder.

**The history** is in `.fabrk/events.jsonl`, one JSON object per line. It has every changed reason, for example `waits: length(item.blocked_by) == 0   [item.blocked_by = ["product#173"]]`.

- It has a line when an item appears or leaves, when a reason changes, and for every start, end and stuck item. An item that no rule wants gets its first reason only in the screen; later changes are in the history too.
- fabrk knows what it saw and what it did itself. When somebody else merges a PR or creates a tag, the history shows that the reason changed, not who did it.

### 7.2 The screen

`fabrk` without a command opens a screen in the style of k9s, with Bubble Tea v2 and the components of Bubbles v2 (table, viewport, text input, keys and help).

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

- **Items** of all added directories are in one list. An item has one line, for the rule whose state comes first: running, stuck, mistake, needs you, queued, settling, waiting, done. Waiting and done items are hidden until `w`. Of the waiting ones, those with the fewest false conditions come first. `WHY` shows the first false condition as `needs …, now …` and how many more there are.
- **The tree:** an item is under its `parent` when fabrk knows that one in the same directory, from any trigger. A family is where its first member would be, and so are the branches in it, so a stuck task brings its epic to the top. A parent that does not fit the filter, or waits while those are hidden, is still shown, in grey and not counted. An item whose parent is unknown, or that is above itself, is on the first level. `T` shows one list without the tree. The tree never changes which rule runs.
- **Needs you** is an item with an open question (4.7), which is then in `WHY`: from a run, or from a rule that only asks (4.8). Another rule of the same item can wait or be queued meanwhile. A stuck item stays stuck, also when it asked.
- **The version** is at the bottom right, or at the top of a small screen. The screen asks GitHub for the newest release of fabrk when it opens and then once an hour, without a token, and shows a newer one with the command to upgrade. A failed question is not shown. A build that is no release is called `dev` with its commit and asks nobody.
- **Directories** are a second list (`:dirs`), with the full path, state, runs, queued, settling and stuck items, and what is wrong: a mistake in the configuration, a failed poll, or `silent`, when the service runs but gave no sign of life for 30 seconds. Such a state begins with `problem:`. `enter` shows the items of one. **Events** of all directories are a third one (`:events`).
- **Keys** are those of k9s wherever both have the same thing. `q` and `esc` go back and never leave the screen; `:q`, `:quit` and `ctrl-c` leave it. `:` opens the prompt, which shows the commands that fit what is written; `tab` completes one, `-` is the last list, `[` and `]` go through the lists. `d` or `enter` opens an item, `l` the output of its newest run.
- **Answer:** `a` answers the question of an item. With several questions, `tab` picks another. The item page shows them in full, how they were sent, or why not.
- **New task:** `n` in the items and the triggers asks for a text and adds it to a trigger with the driver `manual`. When several take tasks, `tab` picks another. The key is only in the head when there is such a trigger.
- **Moving:** arrows, `j`, `k`, `g`, `G`, `ctrl-f`, `ctrl-b` and the mouse wheel.
- **Links:** `o` opens the page of an item in the browser: its field `url`, or else its `id` when that is a link. The item page shows the link, and a click on any link on the screen opens it. The link under the mouse is underlined, and OSC 22 asks the terminal for a hand. Only `http` and `https` are opened. A link that is cut or wrapped is not opened, because its address would be wrong.
- **Filters:** `0` to `9` or `p` project, `t` type, `R` rule, `i` identity, `/` text. They work together, and `q` or `esc` clears them.
- **`enter`** opens an item: every rule with all its conditions, each with `✓` or `✗` and the current value of a false one, its runs and its history. `enter` on a run follows its output. For a run that ended and wrote `FABRK_OUTPUT`, it shows that file.
- **Rules** are a list too (`:rules`): identity, trigger, running commands and their limit, queued, settling, stuck and waiting items, and the condition. `enter` shows the items of a rule, `d` all its settings as written in the HCL, and for each condition how many items it holds back. With a rule as filter, an item is shown as this rule sees it, also when another rule is running.
- **Triggers** are one more list (`:triggers`): identity, driver or command, number of items, interval, next poll, the result of the last one, rules, and what it asks for. `enter` shows the items of a trigger, `d` all its settings as written.
- **The prompt** `:` shows the commands that fit next to the cursor, and all of them when none does.
- **`RULE`** and `IDENTITY` say which rule is next or running, and as whom. **`FINISHED`** is the list of rules that already did their work on the item. There are no percentages, because fabrk cannot know how far a command is.
- **`r`** starts an item now, in any state, with the rule in its line (`R` picks another one) and the entries of its `for_each` that are in the same state:
  - A stuck item is tried again, with every rule that gave up on it. After `max_runs`, the count starts anew.
  - A settling item, or one in the pause before a retry, starts at once.
  - An item that waits, needs you, is done or has a mistake in `when` starts after a question, whatever `when`, `done_when` and `key` say. It starts once: when it ends or fails and `when` is still false, nothing starts again.
  - The limits and the lock of an item count as always; the wish then waits for them. An item that runs, or that only waits for a free slot, is left alone.
  - When `done_when` is already true at such a start, it says nothing about the new run. The run is then finished when its command ends, or when `done_when` was false in between.
  - Without a running service only stuck items can be tried again, because the wish would come true at a moment that nobody expects.
- **`r` on a rule** runs it now: fabrk asks its trigger at once and starts every item that is ready, without `settle` and without the pause before a retry. `when`, `done_when`, `key` and the limits count as always, and stuck items stay stuck. An item that finds no free slot starts later without settling again. The last line then says what happened, for example `work: 2 started, 1 waits for a free slot`, and it stays in the events and the log as `now`. Without a running service nothing is asked, because the wish would come true at a moment that nobody expects.
- **`s`** starts the service, or stops it after a question. In an output it switches autoscroll, as in the logs of k9s. Closing the screen stops nothing.

**Secrets.** Everything on the screen is masked. A configuration with a mistake still gives the secrets that can be read: all of `secret.vars`, all `FABRK_VAR_*`, and the variables. Until the configuration was read once without a mistake, the output of runs is not shown, and the screen says why.

**How it is built.** The screen only reads the files that fabrk writes anyway, so it also works while the service is stopped. The other way, a connection to the service, would show nothing then. `r` writes a small request file that the loop takes, and the answer to a rule comes back as an event.

**Next step after it:** every run gets a tmux session, and `enter` on a run opens it. Opening a run is therefore one replaceable part. Editing the configuration, adding directories and ending a run from the screen come later.

## 8. Safety

- **Values in commands.** An item value put into `run`, `stop` or `workdir` may contain only letters, digits and `. _ : / # @ -`, and may not start with `#` or `-`. Otherwise the run is refused and shown in the screen. A PR title can therefore never become a shell command.
- **Large items.** An item over 128 KB does not fit in an environment variable. It is stuck with that reason; the trigger should print fewer fields.
- **Damaged state.** If `state.json` cannot be read, fabrk refuses to start. Starting with an empty state would repeat finished work. After the file is deleted, fabrk reads from the run folders what is done, without the old failures.
- **`gh` without a scope.** fabrk refuses to start when a trigger command calls `gh` and its text names no `org:`, `repo:` or `user:` (or the same as a flag or path: `--repo`, `-R`, `--owner`, `repos/`, `orgs/` **[detail]**). Without a scope, a search covers all of GitHub. fabrk cannot see inside scripts or query files.
- **The `github` driver** has the same rule for its `query`, and the `linear` driver refuses an empty filter.
- **Text in the terminal.** Item values in the screen and the log are shown on one line, cut after 200 characters, and without control characters, so they cannot change the terminal. Sensitive values are masked there too.
- **Who can edit the configuration.** Changes are used at once, so anyone, or any agent, that can write to the project directory decides which commands run with your tokens. Keep it outside every `workdir`.
- **Text reaches the agent.** Anyone who can comment on an item can talk to the agent that reads it. In public repos the trigger or `when` should filter by author.

## 9. Later, not now

The design leaves room for these. None is built in version 1.

- **Runs in tmux sessions** that the screen can open (7.2).
- **A dashboard** in the browser that reads the same files.
- **Push triggers** such as webhooks.

Out of scope: epics, stacked PRs and merging. Rules, scripts and skills do that; `examples/epics` and `examples/stacked-prs` show it.

## 10. Conventions for skills

- A PR says `Closes #<issue>` and targets the default branch. Otherwise GitHub does not link the two, and a `done_when` that waits for the PR never becomes true.
- A skill that opens a PR opens it as a draft, marks it ready as its last action, and ends. Triggers leave drafts out, so no other agent starts on the PR too early. The lock cannot do this, because an issue and its PR are two items.
- A skill leaves its result on the item (a label, a comment), because `when` and `done_when` can only see the item.

- **Waiting must be visible on the item.** fabrk can only show a reason that a trigger can read. So an item that waits for another one has a blocked-by link, and one that waits for a release or a person has a label or a field that says so. A sentence in a comment is not enough: nobody sees it, and nothing starts when it becomes true.
- **Keep triggers broad and `when` narrow.** A trigger that prints all open issues shows the ones that wait and says why. An item that the trigger leaves out does not exist for fabrk.

## 11. Code

Contracts first, then implementations, as in the owner's other Go projects:

```
cmd/fabrk/                     # the commands
internal/app/                  # wiring: creates the services and connects them
internal/core/                 # all interfaces and errors
internal/core/model/           # the data
internal/services/             # the implementations, one package each
  config/hcl/  config/watch/  trigger/command/  trigger/github/  channel/command/  channel/github/  runner/process/  state/file/
  engine/  loop/
pkg/                           # reusable parts: file lock, hiding secrets
testing/                       # fakes, and tests of the whole program
examples/
```

Dependencies point inward only: `cmd`, `app`, `services`, `core`. A service knows `core`, never another service. Something new, such as a webhook trigger or a daemon, is a new package behind an existing interface. A new driver is a package under `services/trigger/` and one line in `internal/app/trigger.go`, or for a channel under `services/channel/` and in `internal/app/channel.go`.

The engine has no side effects: config, items, state and time in, actions out. The loop around it does the work, so a daemon can reuse it. The loop knows nothing about the terminal: it saves a report, and everything that shows something reads it.

Go 1.27. Files are watched with fsnotify. Commands and flags use Go's own `flag` package.

The repo is public under the MIT licence.

## 12. Step 1 is finished when

All tests use a fake `claude`, never the real one, and run with `go test -race`.

1. All commands of section 7 work.
2. fabrk is killed during a run and started again: no second run, and the exit code is not lost.
3. A comment during a run gives exactly one more run. Three comments before a poll give one run.
4. Two rules, and two configs, that match the same item never run at the same time.
5. A killed run starts again by itself, and is stuck after its retries.
6. An interactive run stays open past one hour, ends when `done_when` turns true, and starts again when it was closed too early with exit code 0.
7. A run sees only the variables of its own identity. A sensitive variable in a command, an unsafe item value, and a `gh` trigger without a scope are refused.
8. A saved change in an HCL file is used without a restart, and running commands go on. A file with a mistake changes nothing and its error is shown.
9. For a chain of items that wait for each other, the screen names for each one what it waits for, and the history shows when that changed. Items that no rule wants are listed.
10. `fabrk plan` on my-org makes sensible decisions and starts nothing.
