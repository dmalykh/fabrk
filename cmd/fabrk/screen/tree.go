package screen

import "github.com/samber/lo"

// branch is an item at its place in the tree.
type branch struct {
	Row
	lines string // drawn before the name
	above bool   // it does not fit the filter, it is only here for the items under it
}

// tree puts each row under its parent. The first row of a family decides where all of it is, so what is urgent stays near the top.
// Parents that are not among the rows come from known.
func tree(rows []Row, known map[string]Row) []branch {
	under := map[string][]string{} // key of a parent, or empty for the first level
	placed := map[string]bool{}
	for _, row := range rows {
		way := []string{row.key()}
		for key := parentOf(row, known); key != ""; key = parentOf(known[key], known) {
			way = append(way, key)
		}
		for index, key := range way {
			if !placed[key] {
				placed[key] = true
				parent := lo.NthOrEmpty(way, index+1)
				under[parent] = append(under[parent], key)
			}
		}
	}

	shown := byKey(rows)
	branches := make([]branch, 0, len(placed))
	var draw func(parent, lines string)
	draw = func(parent, lines string) {
		for index, key := range under[parent] {
			row, fits := shown[key]
			if !fits {
				row = known[key]
			}
			mark, below := "├─ ", "│  "
			if index == len(under[parent])-1 {
				mark, below = "└─ ", "   "
			}
			if parent == "" {
				mark, below = "", ""
			}
			branches = append(branches, branch{Row: row, lines: lines + mark, above: !fits})
			draw(key, lines+below)
		}
	}
	draw("", "")
	return branches
}

// parentOf returns the key of the parent, or nothing when fabrk does not know it. Items that are above each other in a circle have none.
func parentOf(row Row, known map[string]Row) string {
	above := func(row Row) string {
		key := Row{Dir: row.Dir, ItemID: row.Parent}.key()
		if _, found := known[key]; !found || row.Parent == "" {
			return ""
		}
		return key
	}
	start, seen := row.key(), map[string]bool{}
	for key := above(row); key != "" && !seen[key]; key = above(known[key]) {
		if key == start {
			return ""
		}
		seen[key] = true
	}
	return above(row)
}
