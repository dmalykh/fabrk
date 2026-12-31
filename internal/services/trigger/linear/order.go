package linear

import (
	"cmp"
	"math"
	"slices"

	"github.com/samber/lo"
)

// openBefore says for each issue, by its URL, which open ones come earlier in the list of its parent issue or project. A sub-issue
// also waits for what comes before its parent. It knows only the issues that the filter found: to ask for the whole list
// of a project with each of its issues would cost more points than Linear allows.
func openBefore(nodes []issueNode) map[string][]string {
	nodes = lo.UniqBy(nodes, func(node issueNode) string { return node.URL }) // one that moves while the pages are read comes twice
	known := lo.KeyBy(nodes, func(node issueNode) string { return shortURL(node.URL) })
	lists := lo.GroupBy(nodes, issueNode.list)
	before := map[string][]string{}
	for _, node := range nodes {
		seen := map[string]bool{}
		for at, found := node, true; found && !seen[at.URL]; at, found = known[shortURL(at.Parent.URL)] {
			seen[at.URL] = true
			if at.list() == "" {
				break
			}
			earlier := lo.Filter(lists[at.list()], func(other issueNode, _ int) bool { return other.State.open() && other.compare(at) < 0 })
			slices.SortFunc(earlier, issueNode.compare)
			before[node.URL] = append(lo.Map(earlier, func(other issueNode, _ int) string { return shortURL(other.URL) }), before[node.URL]...)
		}
	}
	return before
}

// list is empty for an issue that has neither a parent nor a project.
func (n issueNode) list() string { return cmp.Or(shortURL(n.Parent.URL), n.Project.ID) }

// compare works for two issues of the same list. In a project the milestones come first, and issues without one come last.
func (n issueNode) compare(other issueNode) int {
	if n.Parent.URL != "" {
		return cmp.Compare(lo.FromPtr(n.SubIssueSortOrder), lo.FromPtr(other.SubIssueSortOrder))
	}
	return cmp.Or(cmp.Compare(n.milestone(), other.milestone()), cmp.Compare(n.SortOrder, other.SortOrder))
}

func (n issueNode) milestone() float64 {
	if n.ProjectMilestone == nil {
		return math.Inf(1)
	}
	return n.ProjectMilestone.SortOrder
}
