# The `manual` driver

It gives the tasks that you add by hand, for work that is in no other trigger.

```hcl
trigger "tasks" {
  driver   = "manual"
  identity = identity.me
  every    = "1h"
}

rule "do-task" {
  trigger  = trigger.tasks
  identity = identity.me
  workdir  = "~/work/REPO"
  run      = <<-EOT
    claude -p "Do this task and open a PR: $(jq -r .title <<<"$FABRK_ITEM")"
  EOT
}
```

The driver has no settings. `every` can be long, because fabrk looks at once when you add or remove a task.

## Add a task

- **In the terminal:** `fabrk task "Fix the login"`. When several triggers take tasks, `--dir <dir>` and `--trigger <name>` say which one. A text that begins with `-` goes after `--`.
- **On the screen:** `n`, then the text and `enter`. When several triggers take tasks, `tab` picks another. The screen knows a trigger after fabrk worked with it once.

`fabrk task remove <id>` takes a task out. If its command runs, it goes on.

## Fields of a task

| Field | Meaning |
|---|---|
| `id` | For example `task-k3m9x2p7q4ab`. No other task has it, also not in another project |
| `title` | The text that you wrote |
| `created` | When you added it |

`title` can have any characters, so fabrk refuses `${item.title}` in `run`. Read it from `FABRK_ITEM`, as above.

## When a task is done

When the command ends with exit code 0. The task then stays in the list as done, which `w` on the screen shows, and does not run again. A command that fails is tried again, as in every rule.

A task never changes, so a `done_when` about it never turns true. If the command opens a PR, a trigger of PRs can follow it from there.

The tasks are files in `.fabrk/tasks/<trigger>/` in the project. Another name for the trigger is another folder: its old tasks stay in the old one.
