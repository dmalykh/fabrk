# Every open issue with the label "ready" gets one Claude session.

identity "me" {}

trigger "issues" {
  id       = item.url
  every    = "5m"
  identity = identity.me
  command  = "gh search issues --owner OWNER --state open --label ready --limit 200 --json url,updatedAt"
}

rule "implement" {
  trigger  = trigger.issues
  identity = identity.me
  workdir  = "~/work/REPO"
  run      = "claude -p 'Read the issue ${item.url}, implement it and open a PR'"
}
