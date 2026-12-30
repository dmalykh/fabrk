max_parallel = 6

# Change these two.
variable "repo" {
  default = "OWNER/REPO"
}
variable "workdir" {
  default = "~/work/REPO"
}
variable "deepinfra_key" {
  sensitive = true
}

identity "me" {}

# All voters are one rule, so all of them get this key.
identity "voter" {
  env = {
    DEEPINFRA_API_KEY = var.deepinfra_key
  }
}

trigger "issues" {
  driver   = "github"
  query    = "repo:${var.repo} is:issue is:open label:question"
  identity = identity.me
  every    = "5m"
}

# One Claude reads the issue. It says if the question is worth three opinions, and writes it down for the others.
rule "triage" {
  trigger  = trigger.issues
  identity = identity.me
  workdir  = var.workdir
  result   = ["structured_output"] # there is none when Claude gives no valid answer
  run      = <<-EOT
    claude -p 'Read the issue ${item.url}. Write its question so that it can be answered without the issue. The route is "consensus" for a decision that is hard to change, or else "simple".' \
      --allowedTools 'Bash(gh issue view:*)' --output-format json \
      --json-schema '{"type":"object","properties":{"route":{"enum":["simple","consensus"]},"question":{"type":"string"}},"required":["route","question"]}'
  EOT
}

# Three models get the same question at the same time. None sees the answer of another.
rule "ask" {
  trigger  = trigger.issues
  identity = identity.voter
  workdir  = var.workdir
  timeout  = "10m"
  retries  = 1

  for_each = {
    claude    = "claude -p"
    agy       = "agy -p \"$(cat)\""
    deepinfra = "bash ~/fabrk/consensus/deepinfra.sh deepseek-ai/DeepSeek-V4.1-Flash-1017"
  }

  when = runs.triage.result.structured_output.route == "consensus"
  run  = "jq -r .triage.result.structured_output.question \"$FABRK_RUNS\" | ${each.value}"
}

# The coordinator. A voter that gave up does not hold it up, but two answers are the least.
rule "decide" {
  trigger  = trigger.issues
  identity = identity.me
  workdir  = var.workdir

  when = alltrue([for vote in runs.ask : vote.ended]) && length([for vote in runs.ask : vote if vote.ok]) >= 2
  run  = <<-EOT
    set -o pipefail
    jq '{question: .triage.result.structured_output.question, answers: (.ask | map_values(.result))}' "$FABRK_RUNS" \
      | claude -p 'Several models answered the question on stdin. Say what they agree on, where they differ, and what you recommend.' \
      | tee "$FABRK_OUTPUT" | gh issue comment ${item.url} --body-file -
  EOT
}
