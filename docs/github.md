# The `github` driver

It gives the issues or the PRs that a GitHub search finds, with the fields that rules need. It asks the GraphQL API itself, so it needs neither `gh` nor a query file.

```hcl
trigger "prs" {
  driver   = "github"
  query    = "org:my-org is:pr is:open draft:false"
  reviewer = "reviewer-bot"
  identity = identity.writer
  every    = "2m"
}
```

| Setting | Required | Meaning |
|---|---|---|
| `query` | yes | A search as on github.com. It must have `is:issue` or `is:pr`, and `org:`, `repo:` or `user:` |
| `reviewer` | | Only for PRs: the login whose review counts. Without it, the review of everybody who can push to the repo counts, except the author. In a public repo anybody can approve a PR, and such an approval does not count |
| `project` | | Only for issues: the number of the board that gives `status`. The token then needs the scope `read:project`. Without a board, leave it out and start work with a label or an assignee |

The token is `GH_TOKEN` or `GITHUB_TOKEN` of the trigger's `identity`. The `id` of an item is its URL, unless the trigger has its own `id`.

GitHub returns at most 1,000 items for one search. When there are more, the poll fails instead of leaving some out.

## Examples of `item`

An issue:

```json
{
  "url": "https://github.com/my-org/backend/issues/50",
  "number": 50,
  "title": "Export as CSV",
  "repo": "backend",
  "author": "ann",
  "labels": ["ready"],
  "assignees": ["writer-bot"],
  "status": "In Progress",
  "parent": "",
  "parent_status": "",
  "parent_assignees": [],
  "sub_issues": 0,
  "open_sub_issues": 0,
  "blocked_by": ["https://github.com/my-org/api/issues/7"],
  "open_before": [],
  "pr": "none"
}
```

A PR where the reviewer wants a change and one comment waits for an answer:

```json
{
  "url": "https://github.com/my-org/backend/pull/80",
  "number": 80,
  "title": "Export as CSV",
  "repo": "backend",
  "author": "writer-bot",
  "labels": [],
  "head_sha": "4b1c0e9d5f7a2c3b8e6d1f0a9c8b7a6d5e4f3c2b",
  "base": "main",
  "mergeable": "MERGEABLE",
  "ci": "SUCCESS",
  "needs_review": false,
  "approved": false,
  "changes_requested": true,
  "unanswered": 1,
  "last_comment_id": 123456789,
  "last_reply_at": "2026-01-15T14:57:00Z",
  "last_person_review_at": "",
  "truncated": false
}
```

Issues and PRs are shown as `repo#number`. Their type on the screen is `pr` or `issue`. Set `name` or `type` in the trigger for something else.

The screen shows a sub-issue under its parent issue, and a PR under the first open issue that it closes. GitHub knows that issue when the PR says `Closes #<issue>` and targets the default branch, or when somebody linked them by hand. A trigger with its own `id` needs its own `parent` too, because the driver gives a URL.

## Fields of an issue

| Field | Meaning |
|---|---|
| `url`, `number`, `title`, `author` | |
| `repo` | Name of the repo, without the owner |
| `labels`, `assignees` | Names |
| `status` | The field "Status" on the board `project`. Empty without `project`, or when the issue is not on the board |
| `parent`, `parent_status` | URL and status of the parent issue, or empty |
| `parent_assignees` | Names. With it, [one assignment starts a whole epic](../examples/epics) |
| `sub_issues`, `open_sub_issues` | How many |
| `blocked_by` | URLs of the open issues that block this one |
| `open_before` | URLs of the open issues that come before this one in the list of sub-issues of its parent |
| `pr` | State of the PR that closes it: `open`, `draft`, `merged`, `closed` or `none`. With several PRs, the first one in this order. GitHub links a PR only when it says `Closes #<issue>` and targets the default branch |

## Fields of a PR

| Field | Meaning |
|---|---|
| `url`, `number`, `title`, `author` | |
| `repo` | Name of the repo, without the owner |
| `labels` | Names |
| `head_sha`, `base` | The last commit, and the branch it goes to |
| `mergeable` | `MERGEABLE`, `CONFLICTING` or `UNKNOWN` |
| `ci` | `SUCCESS`, `FAILURE`, `PENDING` or `NONE`. `NONE` means that the last commit is older than five minutes and has no checks |
| `needs_review` | There is no approval or refusal yet, there are new commits after it, or the author answered a refusal. "Update branch" is not a new commit |
| `approved` | The review approves the current code, and nobody else's last review requests changes. Always false when `truncated` is true |
| `changes_requested` | The last approval or refusal of anybody is a refusal, also of somebody who cannot push |
| `unanswered` | How many comments wait for the author (below) |
| `last_comment_id` | The newest of them, or 0. Useful in `key` |
| `last_reply_at` | When the author last answered, or empty. Useful in `key` |
| `last_person_review_at` | When a person who can push last reviewed it or answered in a thread, or empty. The author, the `reviewer` and bots do not count. Useful in `max_runs_key` |
| `truncated` | The PR has more than 100 commits, reviews, threads or comments, so the other fields may miss something |

## What counts as an answer

- **A thread** waits when it is not resolved and somebody other than the author wrote last.
- **A comment under the PR, or the text of a review,** waits until the author writes a comment under the PR. An approval never waits.
- **An answer can name its comment:** `<!-- reply 123 -->`, or with a prefix `<!-- my-tool:reply 123 -->`, where 123 is the `databaseId`. It then answers only this one, so a comment that came in the meantime is not lost.
- **Any other comment that begins with `<!--`** answers nothing and waits for nobody, whoever wrote it. Use this for a status, or for a question to a person. A refusal and a comment in a thread always wait.
- Bots do not wait for an answer, except when the bot is the `reviewer`.

A rule that has a question for a person asks it with a [`channel`](channels.md). The comment of a channel begins with a hidden marker, so it waits for nobody here.
