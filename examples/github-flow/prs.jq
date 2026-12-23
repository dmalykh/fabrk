# One line per PR. WRITER and REVIEWER are GitHub logins from the environment.
def update_branch: .parents.totalCount > 1 and .committedViaWeb and .committer.email == "noreply@github.com";

def unreviewed($login):
  ([.reviews.nodes[] | select(.author.login == $login)] | last | .commit.oid) as $r
  | [.commits.nodes[].commit] as $c
  | ($c | map(.oid) | index($r)) as $i
  | [$c[(if $i == null then 0 else $i + 1 end):][] | select(update_branch | not)] | length;

# What the writer has not answered: open threads whose last comment is not the writer's,
# and comments and reviews with a text that are newer than the writer's last comment.
def waiting($login):
  ([.comments.nodes[] | select(.author.login == $login) | .createdAt] | max // "") as $answered
  | [
      (.reviewThreads.nodes[] | select(.isResolved | not) | .comments.nodes[] | select(.author.login != $login) | {id, at: .createdAt}),
      (.comments.nodes[] | select(.author.login != $login and .createdAt > $answered) | {id, at: .createdAt}),
      (.reviews.nodes[]
        | select(.author.login != $login and .body != "" and (.state == "CHANGES_REQUESTED" or .state == "COMMENTED") and .submittedAt > $answered)
        | {id, at: .submittedAt})
    ];

.data.search.nodes[]
| waiting($ENV.WRITER) as $waiting
| {
    url,
    title,
    head_sha: .headRefOid,
    unreviewed_commits: unreviewed($ENV.REVIEWER),
    waiting_comments: ($waiting | length),
    last_comment_id: ($waiting | sort_by(.at) | last | .id // ""),
    ci: ((.commits.nodes | last | .commit.statusCheckRollup.state) as $state
      | {SUCCESS: "SUCCESS", FAILURE: "FAILURE", ERROR: "FAILURE", PENDING: "PENDING", EXPECTED: "PENDING"}[$state // ""] // "NONE")
  }
