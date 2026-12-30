# Change these three.
variable "owner" {
  default = "OWNER"
}
variable "slack_channel" {
  default = "C0123456789"
}
variable "slack_person" {
  default = "U0123456789"
}

variable "slack_token" {
  sensitive = true
}
variable "reviewer_token" {
  sensitive = true
}

identity "slack" {
  env = {
    SLACK_TOKEN   = var.slack_token
    SLACK_CHANNEL = var.slack_channel
    SLACK_PERSON  = var.slack_person
  }
}
identity "reviewer" {
  env = {
    GH_TOKEN = var.reviewer_token
  }
}

# Every PR that somebody linked in the channel in the last seven days.
trigger "links" {
  id       = item.url
  type     = "pr"
  name     = "${item.repo}#${item.number}"
  filter   = item.owner == var.owner
  command  = "./slack.sh links"
  identity = identity.slack
  every    = "1m"
}

# Questions go to a person in the same channel. The answer is a reply in the thread.
channel "slack" {
  identity     = identity.slack
  send         = "./slack.sh ask"
  receive      = "./slack.sh answers"
  remind_after = ["2h", "24h"]
}

# Reviews the PR, and approves it, comments on it, or asks. A new message with the same link gives a new review.
rule "review" {
  trigger  = trigger.links
  identity = identity.reviewer
  workdir  = "."
  run      = "./review.sh ${item.url}"
  result   = ["verdict"]
  key      = item.ts
  timeout  = "30m"
  retries  = 1
  ask      = channel.slack

  # A second review of the same PR would only annoy people.
  on_uncertain = "stuck"

  # Dollars.
  max_usage_per_day = 20
}

# Marks the message. This rule has the token of Slack, and the one with the agent does not.
rule "mark" {
  trigger  = trigger.links
  identity = identity.slack
  workdir  = "."
  run      = "./slack.sh react ${item.ts} ${runs.review.result.verdict == "approve" ? "white_check_mark" : "speech_balloon"}"
  key      = item.ts
  when     = runs.review.ok && contains(["approve", "comment"], runs.review.result.verdict)
}
