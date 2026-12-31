package linear

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/dmalykh/fabrk/internal/core/model"
)

const projectQuery = `query($filter: ProjectFilter, $after: String) {
  found: projects(filter: $filter, first: 20, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id url name priority
      status { name type }
      lead { displayName }
      labels(first: 20) { nodes { name } }
      issues(first: 250, filter: {state: {type: {nin: ["completed", "canceled", "duplicate"]}}}) { nodes { trashed } }
    }
  }
}`

type projectNode struct {
	ID       string
	URL      string
	Name     string
	Priority float64
	Status   state
	Lead     person
	Labels   list[named]
	Issues   list[child] // only the open ones
}

// project is the item that when, key and done_when see. docs/linear.md explains the fields.
type project struct {
	ID         string   `json:"id"`
	URL        string   `json:"url"`
	Name       string   `json:"name"`
	Status     string   `json:"status"`
	StatusType string   `json:"status_type"`
	Lead       string   `json:"lead"`
	Labels     []string `json:"labels"`
	Priority   float64  `json:"priority"`
	OpenIssues int      `json:"open_issues"`
}

func readProjects(found []json.RawMessage) ([]model.Item, error) {
	items := make([]model.Item, len(found))
	for i, raw := range found {
		var err error
		if items[i], err = readProject(raw); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func readProject(raw json.RawMessage) (model.Item, error) {
	var from projectNode
	if err := json.Unmarshal(raw, &from); err != nil {
		return model.Item{}, fmt.Errorf("read the answer of Linear: %w", err)
	}
	if from.ID == "" {
		return model.Item{}, errors.New("a project of Linear came without an id")
	}
	fields, err := json.Marshal(project{
		ID:         from.ID,
		URL:        from.URL,
		Name:       from.Name,
		Status:     from.Status.Name,
		StatusType: from.Status.Type,
		Lead:       from.Lead.DisplayName,
		Labels:     names(from.Labels),
		Priority:   from.Priority,
		OpenIssues: len(from.Issues.Nodes),
	})
	if err != nil {
		return model.Item{}, fmt.Errorf("write %s: %w", from.ID, err)
	}
	return model.Item{ID: from.ID, Name: from.Name, Type: "project", Raw: fields}, nil
}
