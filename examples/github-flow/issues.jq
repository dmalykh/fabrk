# One line per issue. pr is the state of the linked PR; an open one counts before an old one.
def pr:
  [.closedByPullRequestsReferences.nodes[] | if .state == "OPEN" and .isDraft then "draft" else (.state | ascii_downcase) end] as $prs
  | first((("open", "draft", "merged", "closed") | select(. as $state | $prs | index($state))), "none");

.data.search.nodes[]
| {
    url,
    title,
    labels: [.labels.nodes[].name],
    blocked_by: [.blockedBy.nodes[] | select(.state == "OPEN") | .url],
    pr: pr
  }
