package github

import (
	"strings"

	"github.com/samber/lo"
)

const issueQuery = `query($query: String!, $after: String) {
  search(query: $query, type: ISSUE, first: 50, after: $after) {
    issueCount
    pageInfo { hasNextPage endCursor }
    nodes { ... on Issue {
      url number title
      repository { name }
      author { __typename login }
      labels(first: 100) { nodes { name } }
      assignees(first: 20) { nodes { login } }
      ...board
      parent {
        url
        assignees(first: 20) { nodes { login } }
        subIssues(first: 100) { nodes { url state } } # GitHub allows no more
        ...board
      }
      subIssuesSummary { total completed }
      blockedBy(first: 100) { nodes { url state } }
      closedByPullRequestsReferences(first: 20, includeClosedPrs: true) { nodes { state isDraft } }
    } }
  }
}`

const boardFragment = `
fragment board on Issue {
  projectItems(first: 20) { nodes {
    project { number }
    fieldValueByName(name: "Status") { ... on ProjectV2ItemFieldSingleSelectValue { name } }
  } }
}`

// askForIssues leaves the board out when no project is set: it needs a token with the scope read:project.
func askForIssues(project int) string {
	if project == 0 {
		return strings.ReplaceAll(issueQuery, "...board", "")
	}
	return issueQuery + boardFragment
}

type list[T any] struct {
	TotalCount int
	Nodes      []T
}

type named struct{ Name string }

type account struct {
	Type  string `json:"__typename"`
	Login string
}

type board struct {
	ProjectItems list[struct {
		Project          struct{ Number int }
		FieldValueByName named
	}]
}

// status is empty when the issue is not on the board.
func (b board) status(project int) string {
	for _, item := range b.ProjectItems.Nodes {
		if project != 0 && item.Project.Number == project {
			return item.FieldValueByName.Name
		}
	}
	return ""
}

type issueNode struct {
	board

	URL        string
	Number     int
	Title      string
	Repository named
	Author     account
	Labels     list[named]
	Assignees  list[account]
	Parent     struct {
		board

		URL       string
		Assignees list[account]
		SubIssues list[linkedIssue]
	}
	SubIssuesSummary struct{ Total, Completed int }
	BlockedBy        list[linkedIssue]
	PRs              list[linkedPR] `json:"closedByPullRequestsReferences"`
}

// linkedIssue is empty when the token cannot read the issue.
type linkedIssue struct{ URL, State string }

type linkedPR struct {
	State   string
	IsDraft bool
}

// issue is the item that when, key and done_when see. docs/github.md explains the fields.
type issue struct {
	URL             string   `json:"url"`
	Number          int      `json:"number"`
	Title           string   `json:"title"`
	Repo            string   `json:"repo"`
	Author          string   `json:"author"`
	Labels          []string `json:"labels"`
	Assignees       []string `json:"assignees"`
	Status          string   `json:"status"`
	Parent          string   `json:"parent"`
	ParentStatus    string   `json:"parent_status"`
	ParentAssignees []string `json:"parent_assignees"`
	SubIssues       int      `json:"sub_issues"`
	OpenSubIssues   int      `json:"open_sub_issues"`
	BlockedBy       []string `json:"blocked_by"`
	OpenBefore      []string `json:"open_before"`
	PR              string   `json:"pr"`
}

func newIssue(from issueNode, project int) issue {
	before := lo.TakeWhile(from.Parent.SubIssues.Nodes, func(sibling linkedIssue) bool { return sibling.URL != from.URL })
	return issue{
		URL:             from.URL,
		Number:          from.Number,
		Title:           from.Title,
		Repo:            from.Repository.Name,
		Author:          from.Author.Login,
		Labels:          names(from.Labels),
		Assignees:       logins(from.Assignees),
		Status:          from.status(project),
		Parent:          from.Parent.URL,
		ParentStatus:    from.Parent.status(project),
		ParentAssignees: logins(from.Parent.Assignees),
		SubIssues:       from.SubIssuesSummary.Total,
		OpenSubIssues:   from.SubIssuesSummary.Total - from.SubIssuesSummary.Completed,
		BlockedBy:       open(from.BlockedBy.Nodes),
		OpenBefore:      open(before),
		PR:              stateOf(from.PRs.Nodes),
	}
}

func logins(users list[account]) []string {
	return lo.Map(users.Nodes, func(user account, _ int) string { return user.Login })
}

func open(issues []linkedIssue) []string {
	return lo.FilterMap(issues, func(issue linkedIssue, _ int) (string, bool) { return issue.URL, issue.State == "OPEN" })
}

func names(labels list[named]) []string {
	return lo.Map(labels.Nodes, func(label named, _ int) string { return label.Name })
}

// stateOf: an open PR counts before an old one.
func stateOf(prs []linkedPR) string {
	states := lo.Map(prs, func(pr linkedPR, _ int) string {
		return lo.Ternary(pr.State == "OPEN" && pr.IsDraft, "draft", strings.ToLower(pr.State))
	})
	for _, state := range []string{"open", "draft", "merged", "closed"} {
		if lo.Contains(states, state) {
			return state
		}
	}
	return "none"
}
