max_parallel = 3

# Change these three.
variable "owner" {
  default = "OWNER"
}
variable "writer" {
  default = "WRITER"
}
variable "reviewer" {
  default = "REVIEWER"
}

# From the keyring of gh, after "gh auth login" with both accounts.
variable "writer_token" {
  sensitive = true
  command   = "gh auth token --user WRITER"
}
variable "reviewer_token" {
  sensitive = true
  command   = "gh auth token --user REVIEWER"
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
  query    = "org:${var.owner} is:issue is:open"
  identity = identity.writer
  every    = "5m"
}

trigger "prs" {
  driver   = "github"
  query    = "org:${var.owner} is:pr is:open draft:false author:${var.writer}"
  reviewer = var.reviewer
  identity = identity.writer
  every    = "2m"
}

# The writer builds the issue in a terminal you can talk to.
# The session is closed when the PR is ready for review.
rule "implement" {
  trigger     = trigger.issues
  identity    = identity.writer
  workdir     = "~/work/${var.owner}"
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
  workdir  = "~/work/${var.owner}"
  run      = "claude -p '/chris:review-pr ${item.url}'"

  when     = item.needs_review
  key      = "${item.head_sha} ${item.last_reply_at}"
  settle   = "2m"
  max_runs = 6

  # A review by a person gives the two six more rounds.
  max_runs_key = item.last_person_review_at
}

# The writer answers and fixes comments, from anyone.
rule "answer-review" {
  trigger  = trigger.prs
  identity = identity.writer
  workdir  = "~/work/${var.owner}"
  run      = "claude -p '/chris:check-pr ${item.url}'"

  when     = item.unanswered > 0
  key      = item.last_comment_id
  settle   = "2m"
  max_runs = 6

  max_runs_key = item.last_person_review_at
}

# The writer fixes red CI. Comments come first, because this rule is below answer-review.
rule "fix-ci" {
  trigger  = trigger.prs
  identity = identity.writer
  workdir  = "~/work/${var.owner}"
  run      = "claude -p '/chris:check-pr ${item.url}'"

  when     = item.ci == "FAILURE"
  key      = item.head_sha
  max_runs = 3
}

# After somebody merged the PR. No Claude needed.
rule "close-issue" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = "~/work/${var.owner}"
  run      = "gh issue close ${item.url}"

  when = item.pr == "merged"
}
