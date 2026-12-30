package hcl

import (
	"encoding/json"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

const voting = `
identity "me" {}
trigger "tasks" {
  id       = item.id
  identity = identity.me
  every    = "2m"
  command  = "cat tasks.json"
}
trigger "others" {
  id       = item.id
  identity = identity.me
  every    = "2m"
  command  = "cat others.json"
}
rule "triage" {
  trigger  = trigger.tasks
  identity = identity.me
  workdir  = "."
  run      = "true"
}
rule "elsewhere" {
  trigger  = trigger.others
  identity = identity.me
  workdir  = "."
  run      = "true"
}
rule "ask" {
  trigger  = trigger.tasks
  identity = identity.me
  workdir  = "."
  for_each = { claude = "claude -p", agy = "agy -p" }
  when     = runs.triage.result.route == "consensus"
  run      = "${each.value} # ${each.key}"
}
`

func vote(lines string) map[string]string {
	return map[string]string{"fabrk.hcl": voting + `
rule "decide" {
  trigger  = trigger.tasks
  identity = identity.me
  workdir  = "."
  ` + lines + `
}`}
}

func TestForEach(t *testing.T) {
	cfg, err := load(t, writeProject(t, vote(`run = "true"`)))
	require.NoError(t, err)
	rules := lo.KeyBy(cfg.Rules, func(rule model.Rule) string { return rule.Name })
	assert.Equal(t, []string{"triage", "elsewhere", "ask[agy]", "ask[claude]", "decide"}, lo.Map(cfg.Rules, func(rule model.Rule, _ int) string { return rule.Name }))
	text, err := rules["ask[claude]"].Run.Render(model.Item{Raw: json.RawMessage(`{}`)}, "")
	require.NoError(t, err)
	assert.Equal(t, "claude -p # claude", text)
	assert.Equal(t, `"agy -p"`, rules["ask[agy]"].Text.Each)
	assert.True(t, rules["decide"].Results)
	assert.False(t, rules["elsewhere"].Results, "no rule of its trigger uses results")
}

func TestForEachValues(t *testing.T) {
	for value, want := range map[string][]string{
		`["a", "b"]`:                       {"decide[a]", "decide[b]"},
		`{ x = { model = "m" } }`:          {"decide[x]"},
		`[for n in ["a", "b"] : "v-${n}"]`: {"decide[v-a]", "decide[v-b]"},
	} {
		cfg, err := load(t, writeProject(t, vote("run = \"true\"\nfor_each = "+value)))
		require.NoError(t, err, value)
		names := lo.Map(cfg.Rules, func(rule model.Rule, _ int) string { return rule.Name })
		assert.Equal(t, want, names[4:], value)
	}
}

func TestMistakesInForEachAndRuns(t *testing.T) {
	for lines, want := range map[string]string{
		`for_each = {}`:                                "for_each needs at least one entry",
		`for_each = "a"`:                               "for_each must be a map",
		`for_each = ["a", "a"]`:                        `"a" more than once`,
		`for_each = ["a b"]`:                           `the name "a b" may contain only`,
		`for_each = item.labels`:                       "item cannot be used in for_each",
		`when = each.key == "a"`:                       "each needs for_each",
		`when = runs.nobody.ok`:                        "runs.nobody: there is no such rule",
		`when = runs.decide.ok`:                        "a rule cannot use its own runs",
		`when = runs.elsewhere.ok`:                     "has another trigger",
		`when = runs.triage.okay`:                      "okay",
		`result = []`:                                  "at least one name",
		`result = "a"`:                                 "at least one name",
		`result = item.fields`:                         "item cannot be used in result",
		`when = runs.ask.gemini.ok`:                    "gemini",
		`when = runs.ask.ok`:                           "ok",
		`key = runs.triage.result.version`:             "runs cannot be used in key",
		`when = alltrue([for r in runs.ask : r.ende])`: "ende",
	} {
		_, err := load(t, writeProject(t, vote("run = \"true\"\n"+lines)))
		assert.ErrorContains(t, err, want, lines)
	}
}

func TestFieldsOfAResult(t *testing.T) {
	about := func(lines string) map[string]string {
		files := vote("run = \"true\"\n" + lines)
		files["typed.hcl"] = `
rule "typed" {
  trigger  = trigger.tasks
  identity = identity.me
  workdir  = "."
  for_each = ["a", "b"]
  run      = "true"
  result   = ["route", "note"]
}`
		return files
	}
	for _, lines := range []string{
		`when = runs.typed.a.result.route == "x"`, `when = alltrue([for r in runs.typed : r.result.note == null])`, `when = try(runs.typed.a.result.more, "") == ""`,
	} {
		cfg, err := load(t, writeProject(t, about(lines)))
		require.NoError(t, err, lines)
		assert.Equal(t, []string{"route", "note"}, cfg.Rules[len(cfg.Rules)-1].Fields)
	}
	for _, lines := range []string{`when = runs.typed.a.result.rout == "x"`, `when = alltrue([for r in runs.typed : r.result.rout == "x"])`} {
		_, err := load(t, writeProject(t, about(lines)))
		assert.ErrorContains(t, err, "rout", lines)
	}
}

func TestSecretInForEach(t *testing.T) {
	files := vote("run = \"true\"\nfor_each = [var.key]")
	files["fabrk.hcl"] += "\nvariable \"key\" {\n  sensitive = true\n  default = \"abc\"\n}\n"
	_, err := load(t, writeProject(t, files))
	assert.ErrorContains(t, err, "sensitive variable key cannot be used in for_each")
}

func TestConditionAboutRuns(t *testing.T) {
	const (
		all    = `alltrue([for r in runs.ask : r.ended])`
		enough = `length([for r in runs.ask : r if r.ok]) >= 1`
	)
	outcomes := func(triage, claude, agy model.Outcome) model.Item {
		return model.Item{Raw: json.RawMessage(`{"id":"1"}`), Runs: model.Outcomes{"triage": triage, "ask[claude]": claude, "ask[agy]": agy}}
	}
	ok := func(result string) model.Outcome {
		return model.Outcome{OK: true, Ended: true, Result: json.RawMessage(result)}
	}
	gaveUp, open := model.Outcome{Ended: true}, model.Outcome{}
	for _, test := range []struct {
		when string
		item model.Item
		want bool
		text string // of the first part
	}{
		{all + " && " + enough, outcomes(open, ok(`"yes"`), gaveUp), true, all + "   [runs.ask: agy gave up, claude is finished]"},
		{all + " && " + enough, outcomes(open, gaveUp, gaveUp), false, all + "   [runs.ask: agy gave up, claude gave up]"},
		{all, outcomes(open, ok(`1`), open), false, all + "   [runs.ask: agy is not finished, claude is finished]"},
		{`runs.triage.result.route == "x"`, outcomes(open, open, open), false, `runs.triage.result.route == "x"   [runs.triage is not finished]`},
		{`runs.triage.result.route != "x"`, outcomes(gaveUp, open, open), false, `runs.triage.result.route != "x"   [runs.triage gave up]`},
		{`runs.triage.result.route == "x"`, outcomes(ok(`{"route":"x"}`), open, open), true, `runs.triage.result.route == "x"   [runs.triage.result.route = "x"]`},
		{`runs.triage.result.route == "x"`, outcomes(model.Outcome{OK: true, Ended: true}, open, open), false, `runs.triage.result.route == "x"   [runs.triage is finished without a result]`},
	} {
		cfg, err := load(t, writeProject(t, vote("run = \"true\"\nwhen = "+test.when)))
		require.NoError(t, err)
		rule, _ := lo.Last(cfg.Rules)
		got, err := rule.When.Match(test.item)
		require.NoError(t, err, test.when)
		assert.Equal(t, test.want, got, test.when)
		assert.Equal(t, test.text, rule.When.Explain(test.item)[0].Text)
	}
}

func TestResultInACommandMustBeSafe(t *testing.T) {
	cfg, err := load(t, writeProject(t, vote(`run = "echo ${runs.triage.result}"`)))
	require.NoError(t, err)
	rule, _ := lo.Last(cfg.Rules)
	render := func(outcome model.Outcome) (string, error) {
		return rule.Run.Render(model.Item{Raw: json.RawMessage(`{}`), Runs: model.Outcomes{"triage": outcome}}, "")
	}
	text, err := render(model.Outcome{OK: true, Result: json.RawMessage(`"v1.2"`)})
	require.NoError(t, err)
	assert.Equal(t, "echo v1.2", text)
	_, err = render(model.Outcome{OK: true, Result: json.RawMessage(`"$(rm x)"`)})
	require.ErrorContains(t, err, "not allowed in a command")
	_, err = render(model.Outcome{})
	require.ErrorContains(t, err, "did not finish yet")
}
