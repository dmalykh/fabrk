# Assign an epic to the bot, and its sub-issues are built in their order.

# Change these three.
variable "owner" {
  default = "OWNER"
}
variable "bot" {
  default = "BOT"
}
variable "workdir" {
  default = "~/work"
}

variable "writer_token" {
  sensitive = true
  command   = "gh auth token --user BOT"
}

identity "writer" {
  env = { GH_TOKEN = var.writer_token }
}

trigger "issues" {
  driver   = "github"
  query    = "org:${var.owner} is:issue is:open"
  identity = identity.writer
  every    = "5m"
}

rule "implement" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = var.workdir
  run      = "claude -p 'Implement ${item.url} and open a PR that says Closes and the URL of the issue'"

  # An assignee of the issue counts before one of the epic, so a step for a person stays with that person.
  # Without open_before, everything that nothing blocks starts at the same time.
  when = contains(length(item.assignees) > 0 ? item.assignees : item.parent_assignees, var.bot) && item.sub_issues == 0 && length(item.blocked_by) == 0 && length(item.open_before) == 0

  done_when = contains(["open", "draft", "merged"], item.pr)
}

# Only on the screen.
rule "close-epic" {
  trigger  = trigger.issues
  when     = contains(item.assignees, var.bot) && item.sub_issues > 0 && item.open_sub_issues == 0
  question = "all sub-issues are closed: close the epic"
}
