package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

func (c *terminal) report(dir string, report model.Report) {
	c.t.Helper()
	text, err := json.Marshal(report)
	require.NoError(c.t, err)
	require.NoError(c.t, os.MkdirAll(filepath.Join(dir, ".fabrk"), 0o700))
	require.NoError(c.t, os.WriteFile(filepath.Join(dir, ".fabrk", "report.json"), text, 0o600))
}

func (c *terminal) requests(dir string) []model.Request {
	c.t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, ".fabrk", "requests", "*.json"))
	require.NoError(c.t, err)
	var requests []model.Request
	for _, file := range files {
		text, err := os.ReadFile(file)
		require.NoError(c.t, err)
		var request model.Request
		require.NoError(c.t, json.Unmarshal(text, &request))
		requests = append(requests, request)
		require.NoError(c.t, os.Remove(file))
	}
	return requests
}

func TestDoneBeforeAnythingRuns(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	code, out, errOut := c.call("done", "--all", dir)
	require.Equal(t, 0, code, errOut)
	assert.Regexp(t, `implement +a#1 +a#1`, out)
	assert.NotContains(t, out, "a#2")
	_, out, _ = c.call("plan", dir)
	assert.Contains(t, out, "0 runs would start")
	assert.Regexp(t, `implement +a#1 +a#1 +done`, out)
	_, out, _ = c.call("done", dir, "--all")
	assert.Contains(t, out, "nothing to mark")

	code, _, errOut = c.call("done", "--all")
	assert.Equal(t, 2, code)
	assert.Contains(t, errOut, "needs a directory")
}

func TestCommandsAboutOneItem(t *testing.T) {
	c := newTerminal(t)
	dir, two := c.project("one", rules), c.project("two", rules)
	c.call("add", dir, two)
	c.report(dir, model.Report{
		Time: time.Now(), Rules: []model.RuleReport{{Name: "implement"}, {Name: "close"}},
		Links:   map[string]string{"a#1": "https://example.com/1"},
		Skipped: []model.SkipReport{{ItemID: "gone", Name: "ui#5"}},
		Verdicts: []model.Verdict{
			{Rule: "implement", ItemID: "a#1", Name: "ui#1", State: model.VerdictStuck}, {Rule: "close", ItemID: "a#1", Name: "ui#1", State: model.VerdictWaits},
			{Rule: "implement", ItemID: "a#2", Name: "ui#2", State: model.VerdictWaits},
		},
	})
	c.report(two, model.Report{Time: time.Now(), Verdicts: []model.Verdict{{Rule: "implement", ItemID: "b#2", Name: "ui#2", State: model.VerdictStuck}}})

	code, out, errOut := c.call("retry", "ui#1", "--note", "use the other API")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "one/ui#1 starts again: implement\nfabrk does not run")
	assert.Equal(t, []model.Request{{Rule: "implement", ItemID: "a#1", Note: "use the other API"}}, c.requests(dir))

	for want, args := range map[string][]string{
		"fabrk does not run, start it with":      {"retry", "ui#1", "--rule", "close"},
		"no rule nope sees ui#1":                 {"retry", "ui#1", "--rule", "nope"},
		"fabrk knows no item with this name":     {"retry", "ui#7"},
		"2 items have the name ui#2":             {"skip", "ui#2"},
		"--dir " + two:                           {"skip", "ui#2"},
		"name one item":                          {"skip"},
		"one/ui#1 is not skipped":                {"unskip", "ui#1"},
		"flag provided but not defined: -rule":   {"skip", "ui#1", "--rule", "close"},
		"fabrk does not run, start it with: fab": {"poll"},
	} {
		code, _, errOut := c.call(args...)
		assert.NotEqual(t, 0, code, args)
		assert.Contains(t, errOut, want)
	}
	assert.Empty(t, c.requests(dir))

	_, out, _ = c.call("skip", "https://example.com/1")
	assert.Contains(t, out, "one/ui#1 is skipped until: fabrk unskip ui#1")
	_, _, _ = c.call("unskip", "ui#5")
	_, _, _ = c.call("skip", "--dir", dir, "ui#2")
	_, out, _ = c.call("pause", dir)
	assert.Contains(t, out, "one: nothing new starts until: fabrk resume")
	_, _, _ = c.call("resume")
	assert.Equal(t, []model.Request{
		{Act: model.ActSkip, ItemID: "a#1"}, {Act: model.ActUnskip, ItemID: "gone"}, {Act: model.ActSkip, ItemID: "a#2"}, {Act: model.ActPause}, {Act: model.ActResume},
	}, c.requests(dir))
	assert.Equal(t, []model.Request{{Act: model.ActResume}}, c.requests(two))

	_, out, _ = c.call("done", "ui#1")
	assert.Regexp(t, `one: marked as done, without a run\n +RULE +ITEM +KEY\n +implement +a#1 +a#1`, out)
}
