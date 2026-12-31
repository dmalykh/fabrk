# The `linear` driver

It gives the issues or the projects that a filter finds in Linear, with the fields that rules need. It only reads.

```hcl
trigger "issues" {
  driver = "linear"
  issues = {
    team  = { key = { eq = "ABC" } }
    state = { type = { nin = ["completed", "canceled", "duplicate"] } }
  }
  identity = identity.writer
  every    = "2m"
}
```

| Setting | Required | Meaning |
|---|---|---|
| `issues` | this or `projects` | Gives issues. The value is an [`IssueFilter`](https://linear.app/developers/filtering) of Linear's API, written in HCL |
| `projects` | this or `issues` | Gives projects. The value is a `ProjectFilter` |

The filter cannot be empty, because that would find the whole workspace. Linear checks the names in it, so a wrong one shows up as a failed poll and not in `fabrk validate`. Archived issues and projects are never found.

The key is `LINEAR_API_KEY` of the trigger's `identity`. Create one in Linear under Settings → Security & access → Personal API keys; reading is enough for this driver. For an OAuth token, write `Bearer ` before it.

```hcl
variable "linear_key" {
  sensitive = true
}

identity "writer" {
  env = { LINEAR_API_KEY = var.linear_key }
}
```

## Projects and their issues

The screen shows a sub-issue under its parent issue, and any other issue under its project, when a trigger of the same configuration gives them:

```hcl
trigger "projects" {
  driver   = "linear"
  projects = { status = { type = { eq = "started" } } }
  identity = identity.writer
  every    = "5m"
}

trigger "issues" {
  driver = "linear"
  issues = {
    project = { status = { type = { eq = "started" } } }
    state   = { type = { nin = ["completed", "canceled", "duplicate"] } }
  }
  identity = identity.writer
  every    = "2m"
}

# An issue that nothing blocks and that has no sub-issues of its own.
rule "implement" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = "~/projects"
  run      = "my-agent ${item.url}"
  when     = item.status_type == "unstarted" && item.sub_issues == 0 && length(item.blocked_by) == 0
}
```

An issue that is added to the project later is found by the next poll.

## Build a whole project

Give the bot the project as its lead, and fabrk builds all issues in their order. The filter finds them, so nobody assigns the issues. `isMe` is the owner of the key.

```hcl
trigger "issues" {
  driver = "linear"
  issues = {
    project = { lead = { isMe = { eq = true } }, status = { type = { eq = "started" } } }
    state   = { type = { nin = ["completed", "canceled", "duplicate"] } }
  }
  identity = identity.writer
  every    = "2m"
}

rule "implement" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = "~/projects"
  run      = "my-agent ${item.url}"

  # An issue that is assigned to a person stays with that person. BOT is the display name of the bot.
  when = contains(["", "BOT"], item.assignee) && item.sub_issues == 0 && length(item.blocked_by) == 0 && length(item.open_before) == 0

  # The agent moves the issue on, for example to "In Review".
  done_when = item.status_type == "started"
}
```

For a parent issue instead of a project, the filter is `parent = { assignee = { isMe = { eq = true } } }`.

`open_before` is the order of the list when it is sorted by hand: the milestones first, then the issues in each of them, and issues without a milestone last. A sub-issue also waits for what comes before its parent. The next issue starts when the one before it is completed, canceled or a duplicate. Without `open_before` in `when`, everything that nothing blocks starts at the same time.

It counts only the issues that the trigger's filter finds. So the filter must not leave out open issues of the project, for example by assignee: use `when` for that.

## Ids and names

The `id` of an issue is its URL without the title, for example `https://linear.app/acme/issue/ABC-12`, so a new title does not make it a new item. The `id` of a project is the one that Linear gives it. A trigger with its own `id` needs its own `parent` too.

Issues are shown as `ABC-12`, projects with their name. Their type on the screen is `issue` or `project`. Set `name` or `type` in the trigger for something else.

## Fields of an issue

| Field | Meaning |
|---|---|
| `url`, `title` | The URL is the short one, without the title |
| `identifier` | For example `ABC-12` |
| `team` | Key of the team, for example `ABC` |
| `project`, `project_id` | Name and `id` of the project, or empty |
| `author`, `assignee` | Display names, or empty |
| `labels` | Names, at most 20 |
| `priority` | 0 is none, 1 urgent, 2 high, 3 medium, 4 low |
| `branch` | The name that Linear suggests for a Git branch |
| `status` | Name of the status, as your team calls it |
| `status_type` | `triage`, `backlog`, `unstarted`, `started`, `completed`, `canceled` or `duplicate`. The same in every team |
| `parent`, `parent_status`, `parent_status_type` | URL and status of the parent issue, or empty |
| `sub_issues`, `open_sub_issues` | How many, counted up to 50. Open means not completed, canceled or duplicate |
| `blocked_by` | URLs of the open issues that block this one |
| `open_before` | URLs of the open issues that come before this one in its parent issue or project ([below](#build-a-whole-project)) |

## Fields of a project

| Field | Meaning |
|---|---|
| `id`, `url`, `name` | |
| `status` | Name of the status |
| `status_type` | `backlog`, `planned`, `started`, `paused`, `completed` or `canceled` |
| `lead` | Display name, or empty |
| `labels` | Names, at most 20 |
| `priority` | As for an issue |
| `open_issues` | How many issues are not completed, canceled or duplicate, sub-issues included. Counted up to 250 |

## Limits

- A key can use 3,000,000 points per hour, and more on larger plans. One request costs about 8,000 for each 25 issues, and about 6,000 for each 20 projects. So 100 issues every two minutes cost about a third. A narrow filter costs less.
- When an issue has more than 50 relations to it, the poll fails instead of leaving out a blocker.
