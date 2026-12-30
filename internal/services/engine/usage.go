package engine

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// usageDay is how long the usage of a run counts for the limits. It is not a day of the calendar, or everything would start at midnight.
const usageDay = 24 * time.Hour

// spend notes what a run used. One that does not say it counts as much as its rule usually needs, because a limit must also hold for killed runs.
func (d *decision) spend(run model.Run, status model.RunStatus) {
	at := lo.Ternary(status.Ended.IsZero(), d.in.Now, status.Ended)
	oldest := d.in.Now.Add(-usageDay)
	d.state.Usage = lo.Filter(d.state.Usage, func(spent model.Spent, _ int) bool { return spent.At.After(oldest) })
	if len(d.state.Usage) == 0 {
		d.state.Usage = nil
	}
	if !at.After(oldest) {
		return
	}
	spent := model.Spent{At: at, Rule: run.Rule}
	usual, known := d.state.Usual[run.Rule]
	if status.Note != nil && status.Note.Usage != nil {
		const weight = 0.2 // of the newest one
		spent.Amount = *status.Note.Usage
		d.state.Usual[run.Rule] = lo.Ternary(known, usual+weight*(spent.Amount-usual), spent.Amount)
	} else {
		rule, _ := d.rule(run.Rule)
		if d.in.Config.MaxUsage == 0 && rule.MaxUsage == 0 {
			return
		}
		spent.Amount, spent.Guess = usual, true
	}
	d.state.Usage = append(d.state.Usage, spent)
}

// usedUp says which limit is reached, and when a run may start again. What runs now counts as much as it usually needs.
func (d *decision) usedUp(rule model.Rule) (used, limit float64, until time.Time, reached bool) {
	for _, scope := range []struct {
		limit float64
		fits  func(name string) bool
	}{{rule.MaxUsage, func(name string) bool { return name == rule.Name }}, {d.in.Config.MaxUsage, func(string) bool { return true }}} {
		if scope.limit == 0 {
			continue
		}
		var running float64
		for _, run := range d.in.Active {
			running += lo.Ternary(scope.fits(run.Rule), d.state.Usual[run.Rule], 0)
		}
		for _, action := range d.actions {
			running += lo.Ternary(action.Kind == model.ActionStart && scope.fits(action.Rule.Name), d.state.Usual[action.Rule.Name], 0)
		}
		spent := lo.Filter(d.state.Usage, func(spent model.Spent, _ int) bool {
			return scope.fits(spent.Rule) && spent.At.After(d.in.Now.Add(-usageDay))
		})
		total := running + lo.SumBy(spent, func(spent model.Spent) float64 { return spent.Amount })
		if total < scope.limit {
			continue
		}
		slices.SortFunc(spent, func(a, b model.Spent) int { return a.At.Compare(b.At) })
		free := time.Time{} // when only the end of a run can help
		for rest, index := total, 0; index < len(spent) && rest >= scope.limit; index++ {
			rest -= spent[index].Amount
			if rest < scope.limit {
				free = spent[index].At.Add(usageDay)
			}
		}
		return total, scope.limit, free, true
	}
	return 0, 0, time.Time{}, false
}

// rounded has at most two digits after the point.
func rounded(value float64) string {
	const cents = 100
	return strconv.FormatFloat(math.Round(value*cents)/cents, 'f', -1, 64)
}
