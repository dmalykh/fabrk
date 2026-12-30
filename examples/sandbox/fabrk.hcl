# Claude reviews PRs in a container. It sees one directory, and one token.
variable "sandbox" {
  default = "~/fabrk/sandbox/sandbox.sh"
}
variable "reviewer_token" {
  sensitive = true
}
variable "claude_token" {
  sensitive = true
}

identity "reviewer" {
  env = {
    GH_TOKEN                = var.reviewer_token
    CLAUDE_CODE_OAUTH_TOKEN = var.claude_token
    SANDBOX_IMAGE           = "my-agent"
    SANDBOX_ENV             = "GH_TOKEN CLAUDE_CODE_OAUTH_TOKEN" # what the container gets, besides FABRK_*
  }
}

trigger "prs" {
  driver   = "github"
  query    = "repo:OWNER/REPO is:pr is:open draft:false"
  identity = identity.reviewer
  every    = "2m"
}

rule "review" {
  trigger  = trigger.prs
  identity = identity.reviewer
  workdir  = "~/work/REPO-review" # a clone for this rule alone
  run      = "${var.sandbox} claude -p --dangerously-skip-permissions 'Review ${item.url} and post one GitHub review'"
  stop     = "docker kill fabrk-${run.id}" # a signal to the client does not always reach the container

  when     = item.needs_review
  key      = item.head_sha
  settle   = "2m"
  max_runs = 6
}
