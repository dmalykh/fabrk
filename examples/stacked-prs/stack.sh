#!/bin/bash
# Prints all open issues with a label, and where each of them belongs in the stack: ./stack.sh <owner/repo> <label>
#
# The PR of issue 12 has the branch issue-12. Its description says on which commit of which branch it stands:
#   <!-- stack: issue-11 4b1c0e… -->
set -euo pipefail
repo="$1" label="$2"

issues="$(gh api graphql --paginate --slurp -f owner="${repo%/*}" -f name="${repo#*/}" -f label="$label" -f query='
  query($owner: String!, $name: String!, $label: String!, $endCursor: String) {
    repository(owner: $owner, name: $name) {
      defaultBranchRef { name target { oid } }
      issues(states: OPEN, labels: [$label], first: 100, after: $endCursor) {
        pageInfo { hasNextPage endCursor }
        nodes { number title url blockedBy(first: 50) { nodes { number state repository { nameWithOwner } } } }
      }
    }
  }')"
prs="$(gh pr list --repo "$repo" --state open --limit 1000 --json number,body,isDraft,isCrossRepository,headRefName,headRefOid,baseRefName)"

jq -n --arg repo "$repo" --slurpfile pages <(jq -c ".[]" <<<"$issues") --slurpfile prs <(jq -c ".[]" <<<"$prs") '
  # Another repo can have a branch with the same name.
  ($prs | map(select(.isCrossRepository | not) | {key: .headRefName, value: .}) | from_entries) as $byBranch
  | $pages[0].data.repository.defaultBranchRef as $main
  | [$pages[].data.repository.issues.nodes[]
    | "issue-\(.number)" as $branch
    | $byBranch[$branch] as $pr
    | [.blockedBy.nodes[] | select(.state == "OPEN")] as $blockers
    | $byBranch["issue-\($blockers[0].number)"] as $below
    | (if $blockers == [] then ""
       elif ($blockers | length) > 1 then "more than one open issue: " + ($blockers | map("#\(.number)") | join(", "))
       elif $blockers[0].repository.nameWithOwner != $repo then "an issue in \($blockers[0].repository.nameWithOwner)"
       elif $below == null then "#\($blockers[0].number) has no PR yet"
       elif $below.isDraft then "the PR of #\($blockers[0].number) is a draft"
       else "" end) as $waits
    | (if $waits == "" and $blockers != [] then {base: $below.headRefName, base_sha: $below.headRefOid}
       else {base: $main.name, base_sha: $main.target.oid} end) as $base
    | (($pr.body // "") | capture("<!-- stack: (?<on>[\\w./-]+) (?<at>[0-9a-f]{40}) -->") // {on: "", at: ""}) as $stands
    | {number, title, url, branch: $branch, waits_for: $waits, pr: ($pr.number // 0), pr_base: ($pr.baseRefName // "")}
      + $base
      + {stands_on: $stands.on, stands_at: $stands.at}
      # A PR on the default branch does not move with every commit there. A PR that somebody made by hand never moves.
      + {moved: ($stands.on != "" and ($stands.on != $base.base or $base.base != $main.name and $stands.at != $base.base_sha))}
  ]'
