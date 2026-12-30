# Questions to a person

A command that cannot decide something can ask. fabrk keeps the question, holds the item, brings the question to a person, and runs the rule again with the answer. A trigger has nothing to do with it, so this works for items from anywhere.

## How a rule asks

The command writes its question to the file `$FABRK_QUESTION` and ends. In the next run the answer is in the file `$FABRK_ANSWERS`.

```hcl
channel "owner" {
  driver   = "github"
  identity = identity.writer
  owner    = "ann"
  label    = "needs-owner"
}

rule "build" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = "~/work/my-org"
  ask      = channel.owner
  run      = <<-EOT
    claude -p 'Implement ${item.url} and open a PR. The file in $FABRK_ANSWERS has what the owner answered before. If only the owner can decide something, write one question to the file in $FABRK_QUESTION and stop.'
  EOT
}
```

`$FABRK_ANSWERS` is always there, oldest answer first, and `[]` before the first one:

```json
[
  {
    "question": "Comma or semicolon?",
    "asked": "2026-01-15T14:57:00Z",
    "answer": "Semicolon",
    "answered": "2026-01-15T16:20:00Z"
  }
]
```

While a question is open:

- The item **needs you** on the screen.
- The rule waits, whatever `when` and `key` say. So a label or a comment of the channel starts nothing.
- The other rules wait too, except the other entries of the same `for_each`.
- Asking is not a failure, and it does not count for `max_runs`.

A question ends with an answer, when a person starts the item with `r`, when `done_when` turns true, or when the item was away from its trigger for a week. After an answer the rule runs again when `when` is true and the limits allow it. fabrk forgets the answers when the work is finished.

A question counts when the command ended by itself, with any exit code. It does not count after a timeout or when fabrk stopped the command. Only the first 16 KB are kept.

## When a rule gives up

A rule with `ask` also asks when its item is [stuck](configuration.md#retries-and-max_runs): "build gave up: failed 4 times, last: exit 1. An answer here starts it again." The answer is in `$FABRK_ANSWERS` of the next run, so it can say what to do differently. The other rules go on meanwhile. Without `ask` the item is only shown as stuck, and `r` starts it again.

A person can also give a note without being asked: `fabrk retry ui#48 --note "use the new API"`, or `c` on the screen. The next run finds it in the same file, with an empty `question`.

## A rule that only asks

For work that only a person can do, a rule has a `question` instead of a command:

```hcl
rule "close-epic" {
  trigger  = trigger.issues
  ask      = channel.owner
  when     = item.sub_issues > 0 && item.open_sub_issues == 0
  question = "All sub-issues are closed: release if planned, then close the epic"
}
```

- It is open while `when` is true, and goes away by itself when that is over. An answer ends it too, until `key` changes.
- It runs nothing and costs nothing, and the other rules go on.
- Without `ask` it is only on the screen and in `fabrk answer`.
- `when` must not depend on what the channel does to the item, such as its label. Otherwise the question ends itself and comes back.
- When a channel has it and the item leaves its trigger, it stays for a week, as every question does.

## How a person answers

- **On the screen:** `a` on the item.
- **In the terminal:** `fabrk answer` lists the open questions, and `fabrk answer <id> "Semicolon"` answers one.
- **Through the channel** that the rule names with `ask`.

The first answer counts. The fields that every channel has are in [configuration.md](configuration.md#channel).

When a question cannot be delivered, the page of the item says why. fabrk tries again after `every`, and the question can be answered on the screen meanwhile. The values of sensitive variables are replaced by `***` before a question leaves the computer.

### Reminders

```hcl
channel "owner" {
  # …
  remind_after = ["2h", "24h"]
}
```

The person hears of the question again 2 hours and 24 hours after it was sent, and then not any more. If fabrk was off or the computer slept at both times, only one reminder follows. A question that nobody answers stays open.

## The `github` driver

It writes the question as a comment on the issue or the PR, mentions the owner, and reads the answer there.

| Setting | Required | Meaning |
|---|---|---|
| `owner` | yes | The login of the person. Only their answer counts |
| `label` | | A label that the item has while a question is open. It must exist in the repo |

- The item needs a field `url` with a GitHub issue or PR, or such an `id`. The trigger can be any.
- The token is `GH_TOKEN` or `GITHUB_TOKEN` of the channel's `identity`. It must be allowed to comment, and to set labels when there is a `label`. Use another account than that of `owner`: GitHub notifies nobody about their own comment.
- **An answer** is every comment or review of `owner` after the question, except those that begin with `<!--`. Several are joined. An approval without a text is `Approved`, a refusal without one `Changes requested`, and a 👍 on the question counts when there is nothing else.
- **A reminder** is a new comment that mentions `owner`, because GitHub does not notify about a changed one.
- fabrk writes one question about an issue or PR at a time. The next one follows after the answer.
- When no question is open any more, fabrk takes the label away, also when a person had set it.
- **Do not leave the label out in the query of a trigger** (`-label:needs-owner`), and there is no need for it in `when`: fabrk holds the item itself.

## With commands

For any other way: a chat, a mail, a ticket. [The Slack example](../examples/slack-review) has both commands ready.

```hcl
channel "chat" {
  identity = identity.bot
  send     = "./ask.sh"
  receive  = "./answers.sh"
  every    = "30s"
}
```

**`send`** gets one question as JSON on stdin:

```json
{
  "id": "k3m9x2p7q4ab",
  "question": "Comma or semicolon?",
  "asked": "2026-01-15T14:57:00Z",
  "rule": "build",
  "name": "backend#50",
  "url": "https://github.com/my-org/backend/issues/50",
  "item": { "number": 50 },
  "sent": ""
}
```

`item` is the whole item. What `send` prints, for example the number of the message, is `sent` from then on. When it fails, or when fabrk stopped at the wrong moment, it gets the same `id` again.

With `remind_after`, `send` also gets the reminders: the same JSON with `sent` filled and `"reminder": 1`, then `2`. What it prints then is ignored.

**`receive`** gets an array of all questions that wait for an answer, and prints the answers that came. Nothing is fine too:

```json
{"id": "k3m9x2p7q4ab", "answer": "Semicolon"}
```

It prints one array, or one object after another. It may print an answer again: an answer to a closed question is ignored. Check in `receive` who wrote the answer, because it goes to the agent.

Both run with `bash -c` in the project directory, get two minutes, and must fail with an exit code when something went wrong. The question is free text of an agent, so read it from stdin and never put it into a command line.
