package github

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/samber/lo"
)

const prQuery = `query($query: String!, $after: String) {
  search(query: $query, type: ISSUE, first: 25, after: $after) {
    issueCount
    pageInfo { hasNextPage endCursor }
    nodes { ... on PullRequest {
      url number title
      repository { name }
      author { __typename login }
      headRefOid baseRefName mergeable
      labels(first: 100) { nodes { name } }
      closingIssuesReferences(first: 20) { nodes { url state } }
      head: commits(last: 1) { nodes { commit { committedDate statusCheckRollup { state } } } }
      commits(last: 100) { totalCount nodes { commit { oid committedViaWeb committer { email } parents { totalCount } } } }
      reviews(last: 100) { totalCount nodes { databaseId author { __typename login } authorCanPushToRepository state body submittedAt commit { oid } } }
      reviewThreads(last: 100) { totalCount nodes { isResolved comments(last: 1) { nodes { ...note } } } }
      comments(last: 100) { totalCount nodes { databaseId author { __typename login } createdAt body } }
    } }
  }
}
fragment note on PullRequestReviewComment { databaseId author { __typename login } createdAt body }`

// The first checks appear some seconds after a push.
const checksAppear = 5 * time.Minute

const (
	approved = "APPROVED"
	refused  = "CHANGES_REQUESTED"
)

// replyPattern: a comment of the author can name the comment it answers, for example <!-- reply 123 --> or <!-- my-tool:reply 123 -->.
var replyPattern = regexp.MustCompile(`<!--\s*(?:[\w-]+:)?reply (\d+)\s*-->`)

type note struct {
	ID        int `json:"databaseId"`
	Author    account
	Body      string
	CreatedAt time.Time
}

type review struct {
	ID          int `json:"databaseId"`
	Author      account
	CanPush     bool `json:"authorCanPushToRepository"`
	Body        string
	State       string
	SubmittedAt time.Time
	Commit      struct{ Oid string }
}

type commit struct {
	Oid             string
	CommittedViaWeb bool
	Committer       struct{ Email string }
	Parents         struct{ TotalCount int }
}

// isUpdateBranch: GitHub makes this merge itself, so it has no new code.
func (c commit) isUpdateBranch() bool {
	return c.Parents.TotalCount > 1 && c.CommittedViaWeb && c.Committer.Email == "noreply@github.com"
}

type prNode struct {
	URL         string
	Number      int
	Title       string
	Repository  named
	Author      account
	HeadRefOid  string
	BaseRefName string
	Mergeable   string
	Labels      list[named]
	Closes      list[struct{ URL, State string }] `json:"closingIssuesReferences"`
	Head        list[struct {
		Commit struct {
			CommittedDate     time.Time
			StatusCheckRollup *struct{ State string }
		}
	}]
	Commits       list[struct{ Commit commit }]
	Reviews       list[review]
	ReviewThreads list[struct {
		IsResolved bool
		Comments   list[note]
	}]
	Comments list[note]
}

// pr is the item that when, key and done_when see. docs/github.md explains the fields.
type pr struct {
	URL              string   `json:"url"`
	Number           int      `json:"number"`
	Title            string   `json:"title"`
	Repo             string   `json:"repo"`
	Author           string   `json:"author"`
	Labels           []string `json:"labels"`
	HeadSHA          string   `json:"head_sha"`
	Base             string   `json:"base"`
	Mergeable        string   `json:"mergeable"`
	CI               string   `json:"ci"`
	NeedsReview      bool     `json:"needs_review"`
	Approved         bool     `json:"approved"`
	ChangesRequested bool     `json:"changes_requested"`
	Unanswered       int      `json:"unanswered"`
	LastCommentID    int      `json:"last_comment_id"`
	LastReplyAt      string   `json:"last_reply_at"`
	LastPersonAt     string   `json:"last_person_review_at"`
	Truncated        bool     `json:"truncated"`
}

func newPR(from prNode, reviewer string, now time.Time) pr {
	waiting := from.unanswered(reviewer)
	replied := from.lastReply()
	verdict := from.verdict(reviewer)
	needsReview := verdict == nil || from.hasCommitsAfter(verdict.Commit.Oid) ||
		verdict.State == refused && replied.After(verdict.SubmittedAt)
	changesRequested := from.changesRequested()
	truncated := isCut(from.Commits) || isCut(from.Reviews) || isCut(from.ReviewThreads) || isCut(from.Comments)

	item := pr{
		URL:              from.URL,
		Number:           from.Number,
		Title:            from.Title,
		Repo:             from.Repository.Name,
		Author:           from.Author.Login,
		Labels:           names(from.Labels),
		HeadSHA:          from.HeadRefOid,
		Base:             from.BaseRefName,
		Mergeable:        from.Mergeable,
		CI:               from.ci(now),
		NeedsReview:      needsReview,
		Approved:         !needsReview && verdict.State == approved && !changesRequested && !truncated,
		ChangesRequested: changesRequested,
		Unanswered:       len(waiting),
		Truncated:        truncated,
	}
	if len(waiting) > 0 {
		item.LastCommentID = lo.MaxBy(waiting, func(a, b note) bool { return a.CreatedAt.After(b.CreatedAt) }).ID
	}
	item.LastReplyAt, item.LastPersonAt = stamp(replied), stamp(from.lastPersonReview(reviewer))
	return item
}

// stamp writes the time as GitHub does, or nothing for no time.
func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// parent is the first open issue that the PR closes, or empty.
func (p prNode) parent() string {
	issue, _ := lo.Find(p.Closes.Nodes, func(issue struct{ URL, State string }) bool { return issue.State == "OPEN" })
	return issue.URL
}

// isCut: the PR has more than one question to GitHub returns.
func isCut[T any](items list[T]) bool { return items.TotalCount > len(items.Nodes) }

func (p prNode) isAuthor(user account) bool { return user.Login != "" && user.Login == p.Author.Login }

// verdict is the last approval or refusal that counts. Comments do not change it, as on GitHub.
// Without a reviewer only those count who can push to the repo: in a public one, everybody can approve.
func (p prNode) verdict(reviewer string) *review {
	for index := len(p.Reviews.Nodes) - 1; index >= 0; index-- {
		current := &p.Reviews.Nodes[index]
		counts := lo.Ternary(reviewer == "", current.CanPush && !p.isAuthor(current.Author), current.Author.Login == reviewer)
		if counts && (current.State == approved || current.State == refused) {
			return current
		}
	}
	return nil
}

// lastPersonReview is about people who can push, without the author, the reviewer and bots. An answer in a thread is a review too.
func (p prNode) lastPersonReview(reviewer string) time.Time {
	var last time.Time
	for _, current := range p.Reviews.Nodes {
		person := current.CanPush && !p.isAuthor(current.Author) && current.Author.Type != "Bot" && current.Author.Login != reviewer
		if person && current.SubmittedAt.After(last) {
			last = current.SubmittedAt
		}
	}
	return last
}

// changesRequested: the last approval or refusal of anybody is a refusal.
func (p prNode) changesRequested() bool {
	last := map[string]string{}
	for _, current := range p.Reviews.Nodes {
		if current.State == approved || current.State == refused {
			last[current.Author.Login] = current.State
		}
	}
	return lo.Contains(lo.Values(last), refused)
}

// hasCommitsAfter is true for a commit that is gone too, for example after a rebase.
func (p prNode) hasCommitsAfter(oid string) bool {
	_, index, found := lo.FindIndexOf(p.Commits.Nodes, func(node struct{ Commit commit }) bool { return oid != "" && node.Commit.Oid == oid })
	return !found || lo.ContainsBy(p.Commits.Nodes[index+1:], func(node struct{ Commit commit }) bool { return !node.Commit.isUpdateBranch() })
}

// isMarked: the comment begins with a hidden marker, so a tool wrote it as a status or as a question to somebody else.
func isMarked(body string) bool { return strings.HasPrefix(body, "<!--") }

// answers are the comments of the author under the PR, without those that begin with a hidden marker and name no comment:
// a status, or a question to somebody.
func (p prNode) answers() []note {
	return lo.Filter(p.Comments.Nodes, func(comment note, _ int) bool {
		return p.isAuthor(comment.Author) && (!isMarked(comment.Body) || replyPattern.MatchString(comment.Body))
	})
}

func (p prNode) lastReply() time.Time {
	times := lo.Map(p.answers(), func(answer note, _ int) time.Time { return answer.CreatedAt })
	for _, thread := range p.ReviewThreads.Nodes {
		for _, last := range thread.Comments.Nodes {
			if p.isAuthor(last.Author) {
				times = append(times, last.CreatedAt)
			}
		}
	}
	return lo.MaxBy(times, time.Time.After)
}

// unanswered returns what the author has to answer: open threads where somebody else wrote last, and comments and
// reviews under the PR. A plain answer is for everything before it; one that names comments is for these only.
func (p prNode) unanswered(reviewer string) []note {
	var until time.Time
	named := map[int]bool{}
	for _, answer := range p.answers() {
		replies := replyPattern.FindAllStringSubmatch(answer.Body, -1)
		for _, reply := range replies {
			if id, err := strconv.Atoi(reply[1]); err == nil {
				named[id] = true
			}
		}
		if len(replies) == 0 && answer.CreatedAt.After(until) {
			until = answer.CreatedAt
		}
	}
	waits := func(comment note) bool {
		isBot := comment.Author.Type == "Bot" && comment.Author.Login != reviewer
		return !isBot && !p.isAuthor(comment.Author)
	}

	var waiting []note
	for _, thread := range p.ReviewThreads.Nodes {
		if !thread.IsResolved {
			waiting = append(waiting, lo.Filter(thread.Comments.Nodes, func(last note, _ int) bool { return waits(last) })...)
		}
	}
	general := lo.Filter(p.Comments.Nodes, func(comment note, _ int) bool { return !isMarked(comment.Body) })
	for _, current := range p.Reviews.Nodes {
		if current.Body != "" && (current.State == refused || current.State == "COMMENTED" && !isMarked(current.Body)) {
			general = append(general, note{ID: current.ID, Author: current.Author, CreatedAt: current.SubmittedAt})
		}
	}
	return append(waiting, lo.Filter(general, func(comment note, _ int) bool {
		return waits(comment) && comment.CreatedAt.After(until) && !named[comment.ID]
	})...)
}

func (p prNode) ci(now time.Time) string {
	if len(p.Head.Nodes) == 0 {
		return "NONE"
	}
	head := p.Head.Nodes[0].Commit
	if head.StatusCheckRollup == nil {
		return lo.Ternary(now.Sub(head.CommittedDate) < checksAppear, "PENDING", "NONE")
	}
	switch head.StatusCheckRollup.State {
	case "SUCCESS":
		return "SUCCESS"
	case "FAILURE", "ERROR":
		return "FAILURE"
	default:
		return "PENDING"
	}
}
