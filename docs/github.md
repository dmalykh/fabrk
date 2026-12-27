# The `github` driver

It gives the issues or the PRs that a GitHub search finds, with the fields that rules need. It asks the GraphQL API itself, so it needs neither `gh` nor a query file.

```hcl
source "prs" {
  driver   = "github"
  query    = "org:my-org is:pr is:open draft:false -label:needs-owner"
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
| `question_label`, `questions`, `owner` | | A label that means "waits for a person", the hidden markers that begin a question, and the login of who answers ([below](#questions-to-a-person)). All three or none |

The token is `GH_TOKEN` or `GITHUB_TOKEN` of the source's `identity`. The `id` of an item is its URL, unless the source has its own `id`.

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
  "sub_issues": 0,
  "open_sub_issues": 0,
  "blocked_by": ["https://github.com/my-org/api/issues/7"],
  "pr": "none",
  "asked_at": "",
  "asked_by": "",
  "question": "",
  "question_open": false,
  "answered_at": ""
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
  "truncated": false,
  "asked_at": "",
  "asked_by": "",
  "question": "",
  "question_open": false,
  "answered_at": "",
  "owner_approved_at": ""
}
```

Issues and PRs are shown as `repo#number`. Their type on the screen is `pr` or `issue`. Set `name` or `type` in the source for something else.

The screen shows a sub-issue under its parent issue, and a PR under the first open issue that it closes. GitHub knows that issue when the PR says `Closes #<issue>` and targets the default branch, or when somebody linked them by hand. A source with its own `id` needs its own `parent` too, because the driver gives a URL.

## Fields of an issue

| Field | Meaning |
|---|---|
| `url`, `number`, `title`, `author` | |
| `repo` | Name of the repo, without the owner |
| `labels`, `assignees` | Names |
| `status` | The field "Status" on the board `project`. Empty without `project`, or when the issue is not on the board |
| `parent`, `parent_status` | URL and status of the parent issue, or empty |
| `sub_issues`, `open_sub_issues` | How many |
| `blocked_by` | URLs of the open issues that block this one |
| `pr` | State of the PR that closes it: `open`, `draft`, `merged`, `closed` or `none`. With several PRs, the first one in this order. GitHub links a PR only when it says `Closes #<issue>` and targets the default branch |
| `asked_at` | When the question was asked, or empty. Useful in `key` |
| `asked_by` | Who set `question_label` last. With it a rule can leave a label alone that a person set |
| `question` | The marker of the question, one of `questions` |
| `question_open` | There is a question and `owner` has not answered it |
| `answered_at` | When `owner` last answered it, or empty. Useful in `key` |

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
| `truncated` | The PR has more than 100 commits, reviews, threads or comments, so the other fields may miss something |
| `asked_at` | When the question was asked, or empty. Useful in `key` |
| `asked_by` | Who set `question_label` last. With it a rule can leave a label alone that a person set |
| `question` | The marker of the question, one of `questions` |
| `question_open` | There is a question and `owner` has not answered it |
| `answered_at` | When `owner` last answered it, or empty. Useful in `key` |
| `owner_approved_at` | When `owner` approved the PR after the question, or empty |

## What counts as an answer

- **A thread** waits when it is not resolved and somebody other than the author wrote last.
- **A comment under the PR, or the text of a review,** waits until the author writes a comment under the PR. An approval never waits.
- **An answer can name its comment:** `<!-- reply 123 -->`, or with a prefix `<!-- my-tool:reply 123 -->`, where 123 is the `databaseId`. It then answers only this one, so a comment that came in the meantime is not lost.
- **Any other comment that begins with `<!--`** answers nothing and waits for nobody, whoever wrote it. Use this for a status, or for a question to a person. A refusal and a comment in a thread always wait.
- Bots do not wait for an answer, except when the bot is the `reviewer`.

## Questions to a person

An agent that cannot decide something can set a label and write a comment that begins with a hidden marker, such as `<!-- question -->`. The label stops the other rules. This source then says whether the person answered:

```hcl
source "issues" {
  driver         = "github"
  query          = "org:my-org is:issue is:open"
  question_label = "needs-owner"
  questions      = ["question"]
  owner          = "ann"
  identity       = identity.writer
  every          = "5m"
}

# Ann answered: let the work go on.
rule "answered" {
  source   = source.issues
  identity = identity.writer
  workdir  = "~/projects"
  run      = "gh issue edit ${item.url} --remove-label needs-owner"
  when     = item.asked_by == "writer-bot" && item.answered_at != ""
  key      = item.answered_at
}

# No answer for 4 hours: look at the issue again.
rule "recheck" {
  source   = source.issues
  identity = identity.writer
  workdir  = "~/projects"
  run      = "gh issue edit ${item.url} --remove-label needs-owner"
  when     = item.asked_by == "writer-bot" && item.question_open
  key      = item.asked_at
  settle   = "4h"
}
```

- **The question** is the newest comment or review that begins with one of the markers, unless `owner` wrote it. It counts from the moment when both the comment and the label are there.
- **An answer** is what `owner` does after that: a comment or a review that does not begin with a hidden marker, or a 👍 on the question. On a PR, `owner_approved_at` tells an approval from other answers.
- The fields are empty, and `question_open` is false, when the item does not have the label, or when no question is found in the last 100 comments and 100 reviews.
- Items with the label cost one more request for each page of results.
