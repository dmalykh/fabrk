max_parallel = 3
on_stuck     = "gh issue comment ${item.url} --body 'fabrk gave up on this'"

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

variable "writer_token" {
  sensitive = true
}
variable "reviewer_token" {
  sensitive = true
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

source "issues" {
  id       = item.url
  every    = "5m"
  identity = identity.writer
  command  = "gh api graphql --paginate -F query=@issues.graphql -f q='org:${var.owner} is:issue is:open' --jq \"$(cat issues.jq)\""
}

source "prs" {
  id       = item.url
  every    = "2m"
  identity = identity.writer
  command  = "WRITER=${var.writer} REVIEWER=${var.reviewer} gh api graphql --paginate -F query=@prs.graphql -f q='org:${var.owner} is:pr is:open draft:false author:${var.writer}' --jq \"$(cat prs.jq)\""
}

# The writer builds the issue in a terminal you can talk to.
# The session is closed when the PR is ready for review.
rule "implement" {
  source      = source.issues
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
  source   = source.prs
  identity = identity.reviewer
  workdir  = "~/work/${var.owner}"
  run      = "claude -p '/chris:review-pr ${item.url}'"

  when     = item.unreviewed_commits > 0
  key      = item.head_sha
  settle   = "2m"
  max_runs = 6
}

# The writer answers and fixes comments, from anyone.
rule "answer-review" {
  source   = source.prs
  identity = identity.writer
  workdir  = "~/work/${var.owner}"
  run      = "claude -p '/chris:check-pr ${item.url}'"

  when     = item.waiting_comments > 0
  key      = item.last_comment_id
  settle   = "2m"
  max_runs = 6
}

# The writer fixes red CI. Comments come first, because this rule is below answer-review.
rule "fix-ci" {
  source   = source.prs
  identity = identity.writer
  workdir  = "~/work/${var.owner}"
  run      = "claude -p '/chris:check-pr ${item.url}'"

  when     = item.ci == "FAILURE"
  key      = item.head_sha
  max_runs = 3
}

# After somebody merged the PR. No Claude needed.
rule "close-issue" {
  source   = source.issues
  identity = identity.writer
  workdir  = "~/work/${var.owner}"
  run      = "gh issue close ${item.url}"

  when = item.pr == "merged"
}
