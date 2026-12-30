# Change these two. The checkout is a clone of the repo that only fabrk uses.
variable "repo" {
  default = "OWNER/REPO"
}
variable "checkout" {
  default = "~/work/REPO"
}

variable "writer_token" {
  sensitive = true
}

identity "writer" {
  env = {
    GH_TOKEN = var.writer_token
  }
}

# All open issues with the label, and what stack.sh knows about their place in the stack.
trigger "issues" {
  id       = item.url
  type     = "issue"
  name     = "#${item.number}"
  command  = "./stack.sh ${var.repo} ready"
  identity = identity.writer
  every    = "2m"
}

# Builds an issue on top of the PR of the issue that blocks it. So nobody waits for a merge.
rule "implement" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = var.checkout
  run      = "~/fabrk/stacked-prs/implement.sh"
  timeout  = "4h"

  when      = item.waits_for == ""
  done_when = item.pr != 0
}

# Moves a PR when the one below it changed or was merged. The PRs above follow one after another.
rule "restack" {
  trigger  = trigger.issues
  identity = identity.writer
  workdir  = var.checkout
  run      = "~/fabrk/stacked-prs/restack.sh"

  when   = item.pr != 0 && item.waits_for == "" && item.moved
  key    = "${item.base} ${item.base_sha}"
  settle = "2m"
}
