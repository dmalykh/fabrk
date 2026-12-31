package linear

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Linear refuses a query of more than 10,000 points. A page of this one costs about 8,000, and Linear counts what is asked for, not what is found.
const issueQuery = `query($filter: IssueFilter, $after: String) {
  found: issues(filter: $filter, first: 25, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {
      url identifier title priority branchName sortOrder subIssueSortOrder
      team { key }
      project { id name }
      projectMilestone { sortOrder }
      creator { displayName }
      assignee { displayName }
      labels(first: 20) { nodes { name } }
      state { name type }
      parent { url state { name type } }
      children(first: 50, includeArchived: true) { nodes { trashed } }
      openChildren: children(first: 50, filter: {state: {type: {nin: ["completed", "canceled", "duplicate"]}}}) { nodes { trashed } }
      inverseRelations(first: 50) { pageInfo { hasNextPage } nodes { type issue { url trashed state { type } } } }
    }
  }
}`

// titlePattern is a URL with the title at the end. It works without the title too, which can change.
var titlePattern = regexp.MustCompile(`^(https://[^/]+/[^/]+/issue/[^/]+)/.*$`)

func shortURL(url string) string { return titlePattern.ReplaceAllString(url, "$1") }

type list[T any] struct {
	PageInfo struct {
		HasNextPage bool
		EndCursor   string
	}
	Nodes []T
}

type named struct{ Name string }

type person struct{ DisplayName string }

type state struct{ Name, Type string }

func (s state) open() bool {
	return !lo.Contains([]string{"completed", "canceled", "duplicate"}, s.Type)
}

type child struct{ Trashed bool }

type issueNode struct {
	URL               string
	Identifier        string
	Title             string
	Priority          float64
	BranchName        string
	Team              struct{ Key string }
	SortOrder         float64
	SubIssueSortOrder *float64
	Project           struct{ ID, Name string }
	ProjectMilestone  *struct{ SortOrder float64 }
	Creator           person
	Assignee          person
	Labels            list[named]
	State             state
	Parent            struct {
		URL   string
		State state
	}
	Children         list[child]
	OpenChildren     list[child]
	InverseRelations list[struct {
		Type  string
		Issue struct {
			URL     string
			Trashed bool
			State   state
		}
	}]
}

// issue is the item that when, key and done_when see. docs/linear.md explains the fields.
type issue struct {
	URL              string   `json:"url"`
	Identifier       string   `json:"identifier"`
	Title            string   `json:"title"`
	Team             string   `json:"team"`
	Project          string   `json:"project"`
	ProjectID        string   `json:"project_id"`
	Author           string   `json:"author"`
	Assignee         string   `json:"assignee"`
	Labels           []string `json:"labels"`
	Priority         float64  `json:"priority"`
	Branch           string   `json:"branch"`
	Status           string   `json:"status"`
	StatusType       string   `json:"status_type"`
	Parent           string   `json:"parent"`
	ParentStatus     string   `json:"parent_status"`
	ParentStatusType string   `json:"parent_status_type"`
	SubIssues        int      `json:"sub_issues"`
	OpenSubIssues    int      `json:"open_sub_issues"`
	BlockedBy        []string `json:"blocked_by"`
	OpenBefore       []string `json:"open_before"`
}

func readIssues(found []json.RawMessage) ([]model.Item, error) {
	nodes := make([]issueNode, len(found))
	for i, raw := range found {
		if err := json.Unmarshal(raw, &nodes[i]); err != nil {
			return nil, fmt.Errorf("read the answer of Linear: %w", err)
		}
	}
	before := openBefore(nodes)
	items := make([]model.Item, len(nodes))
	for i, node := range nodes {
		var err error
		if items[i], err = readIssue(node, before[node.URL]); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func readIssue(from issueNode, before []string) (model.Item, error) {
	if from.URL == "" {
		return model.Item{}, errors.New("an issue of Linear came without a URL")
	}
	if from.InverseRelations.PageInfo.HasNextPage {
		return model.Item{}, fmt.Errorf("%s has more than 50 relations, so its blockers are not known", from.Identifier)
	}
	blockers := []string{}
	for _, relation := range from.InverseRelations.Nodes {
		if relation.Type == "blocks" && relation.Issue.State.open() && !relation.Issue.Trashed {
			blockers = append(blockers, shortURL(relation.Issue.URL))
		}
	}
	fields, err := json.Marshal(issue{
		URL:              shortURL(from.URL),
		Identifier:       from.Identifier,
		Title:            from.Title,
		Team:             from.Team.Key,
		Project:          from.Project.Name,
		ProjectID:        from.Project.ID,
		Author:           from.Creator.DisplayName,
		Assignee:         from.Assignee.DisplayName,
		Labels:           names(from.Labels),
		Priority:         from.Priority,
		Branch:           from.BranchName,
		Status:           from.State.Name,
		StatusType:       from.State.Type,
		Parent:           shortURL(from.Parent.URL),
		ParentStatus:     from.Parent.State.Name,
		ParentStatusType: from.Parent.State.Type,
		SubIssues:        lo.CountBy(from.Children.Nodes, func(child child) bool { return !child.Trashed }),
		OpenSubIssues:    len(from.OpenChildren.Nodes),
		BlockedBy:        blockers,
		OpenBefore:       append([]string{}, before...),
	})
	if err != nil {
		return model.Item{}, fmt.Errorf("write %s: %w", from.Identifier, err)
	}
	return model.Item{
		ID: shortURL(from.URL), Name: from.Identifier, Type: "issue", Raw: fields,
		Parent: cmp.Or(shortURL(from.Parent.URL), from.Project.ID),
	}, nil
}

func names(labels list[named]) []string {
	return lo.Map(labels.Nodes, func(label named, _ int) string { return label.Name })
}
