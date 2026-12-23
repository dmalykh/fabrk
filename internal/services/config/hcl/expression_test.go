package hcl

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// loadRule returns a rule with the given lines instead of the run command.
func loadRule(t *testing.T, lines string) model.Rule {
	t.Helper()
	if !strings.Contains(lines, "run =") {
		lines += "\nrun = \"x\""
	}
	cfg, err := load(t, writeProject(t, change(t, `run      = "echo ${item.url}"`, lines)))
	require.NoError(t, err)
	return cfg.Rules[0]
}

func item(raw string) model.Item { return model.Item{ID: "id", Raw: []byte(raw)} }

func TestMatch(t *testing.T) {
	tests := []struct {
		when, item string
		want       bool
	}{
		{`contains(item.labels, "ready")`, `{"labels":["a","ready"]}`, true},
		{`contains(item.labels, "ready")`, `{"labels":[]}`, false},
		{`item.n > 0`, `{"n":1}`, true},
		{`item.n > 0`, `{"n":0}`, false},
		{`lookup(item.m, "a", "") == "x"`, `{"m":{"a":"x"}}`, true},
		{`lookup(item.m, "a", "") == "x"`, `{"m":{"b":1}}`, false},
		{`lookup(item.m, "a", "") == "x"`, `{"m":{}}`, false},
		{`length(item.labels) == 0`, `{"labels":[]}`, true},
		{`try(item.nope, "") == ""`, `{}`, true},
		{`true`, `{}`, true},
	}
	for _, test := range tests {
		got, err := loadRule(t, "when = "+test.when).When.Match(item(test.item))
		require.NoError(t, err, test.when)
		assert.Equal(t, test.want, got, "%s with %s", test.when, test.item)
	}
}

func TestMatchErrors(t *testing.T) {
	_, err := loadRule(t, "when = item.nope").When.Match(item(`{"n":1}`))
	assert.ErrorContains(t, err, "nope")
	_, err = loadRule(t, "when = item.n > 0").When.Match(item(`{"n":null}`))
	assert.Error(t, err)
	_, err = loadRule(t, "when = item.n").When.Match(item(`{"n":null}`))
	assert.Error(t, err)
}

func TestExplain(t *testing.T) {
	const raw = `{"labels":["ready"],"blocked_by":["a#1"],"pr":"none"}`
	explain := func(when, raw string) []model.Part { return loadRule(t, "when = "+when).When.Explain(item(raw)) }

	assert.Equal(t, []model.Part{
		{OK: true, Text: `contains(item.labels, "ready")   [item.labels = ["ready"]]`},
		{OK: false, Text: `length(item.blocked_by) == 0   [item.blocked_by = ["a#1"]]`},
	}, explain(`contains(item.labels, "ready") && length(item.blocked_by) == 0`, raw))

	assert.Len(t, explain(`(item.pr == "a" && item.pr == "b") && item.pr == "c"`, raw), 3)
	assert.Equal(t, []model.Part{{Text: `item.pr == "open" || item.pr == "merged"   [item.pr = "none"]`}},
		explain(`item.pr == "open" || item.pr == "merged"`, raw), "each value is named once")

	broken := explain(`item.pr == "none" && item.nope > 1`, raw)
	require.Len(t, broken, 2)
	assert.True(t, broken[0].OK)
	assert.False(t, broken[1].OK)
	assert.Contains(t, broken[1].Text, "nope")
}

func TestExplainIsSafeToPrint(t *testing.T) {
	rule := loadRule(t, `when = item.title == var.writer_token`)

	text := rule.When.Explain(item(`{"title":"\u001b[2J\nx\u009b\u202ey"}`))[0].Text
	for _, char := range text {
		assert.True(t, char >= ' ' && char < 0x7f, "%U in %s", char, text)
	}
	assert.NotContains(t, text, "s3cret")

	text = rule.When.Explain(item(`{"title":"` + strings.Repeat("я", 300) + `"}`))[0].Text
	assert.Contains(t, text, strings.Repeat("я", 199)+"...")
	assert.NotContains(t, text, strings.Repeat("я", 200))
}

func TestRenderNumberIsExact(t *testing.T) {
	for _, key := range []string{`item.c`, `"${item.c}"`} {
		got, err := loadRule(t, "key = "+key).Key.Render(item(`{"c": 2718281828459045}`), "")
		require.NoError(t, err)
		assert.Equal(t, "2718281828459045", got)
	}
}

func TestRenderRun(t *testing.T) {
	got, err := loadRule(t, `run = "x '${item.url}' ${run.id}"`).Run.Render(item(`{"url":"https://github.com/a/b/pull/80"}`), "k3m9x2p7q4ab")
	require.NoError(t, err)
	assert.Equal(t, "x 'https://github.com/a/b/pull/80' k3m9x2p7q4ab", got)
}

func TestRenderRefusesUnsafe(t *testing.T) {
	tests := []struct{ run, item, path string }{
		{`"x ${item.title}"`, `{"title":"'; rm -rf ~; '"}`, "item.title"},
		{`"x ${item.title}"`, `{"title":"a\nb"}`, "item.title"},
		{`"x ${item.title}"`, `{"title":"a\n"}`, "item.title"},
		{`"x ${item.title}"`, `{"title":"$(id)"}`, "item.title"},
		{`"x ${item.title}"`, `{"title":"a b"}`, "item.title"},
		{`"x ${item.title}"`, `{"title":"#12"}`, "item.title"}, // the rest of the line would be a comment
		{`"x ${item.title}"`, `{"title":"--all"}`, "item.title"},
		{`"x ${join(" ", item.labels)}"`, `{"labels":["ok","a;b"]}`, "item.labels"},
		{`"x ${upper(item.title)}"`, `{"title":"$(id)"}`, "item.title"},
		{`"x ${item.author.name}"`, `{"author":{"name":"a b"}}`, "item.author.name"},
		{`"x ${lookup(item, "title", "")}"`, `{"title":"a b"}`, "item"},
		{`"x ${join(" ", [for k, v in item.m : k])}"`, `{"m":{"a;b":"c"}}`, "item.m"},
	}
	for _, test := range tests {
		_, err := loadRule(t, "run = "+test.run).Run.Render(item(test.item), "r")
		require.ErrorIs(t, err, core.ErrUnsafeValue, test.run)
		assert.ErrorContains(t, err, test.path)
	}
}

func TestRenderLiteralTextIsFree(t *testing.T) {
	got, err := loadRule(t, `run = "gh x --body 'a b' \"$(cat x)\" ${item.n}"`).Run.Render(item(`{"n":1.5,"title":"a b"}`), "r")
	require.NoError(t, err)
	assert.Equal(t, `gh x --body 'a b' "$(cat x)" 1.5`, got)
}

func TestRenderKeyIsNotChecked(t *testing.T) {
	got, err := loadRule(t, "key = item.title").Key.Render(item(`{"title":"a b"}`), "")
	require.NoError(t, err)
	assert.Equal(t, "a b", got)
}

func TestRenderErrors(t *testing.T) {
	for _, raw := range []string{`{}`, `{"c":null}`, `{"c":["a"]}`, ``} {
		_, err := loadRule(t, "key = item.c").Key.Render(item(raw), "")
		assert.Error(t, err, raw)
	}
}

func TestRenderWorkdir(t *testing.T) {
	for workdir, want := range map[string]string{
		"~/a": home + "/a", "~": home, "/a~b": "/a~b", "/a/${item.repo}": "/a/r",
	} {
		rule := func() model.Rule {
			cfg, err := load(t, writeProject(t, change(t, `"~/work"`, `"`+workdir+`"`)))
			require.NoError(t, err)
			return cfg.Rules[0]
		}()
		got, err := rule.Workdir.Render(item(`{"repo":"r"}`), "")
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	dir := writeProject(t, change(t, `"~/work"`, `"sub"`))
	cfg, err := load(t, dir)
	require.NoError(t, err)
	got, err := cfg.Rules[0].Workdir.Render(item(`{}`), "")
	require.NoError(t, err)
	assert.Equal(t, dir+"/sub", got, "a relative path starts at the project directory")
}
