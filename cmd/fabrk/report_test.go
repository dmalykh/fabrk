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

func (c *terminal) history(dir string, events ...model.Event) {
	c.t.Helper()
	var lines []byte
	for _, event := range events {
		line, err := json.Marshal(event)
		require.NoError(c.t, err)
		lines = append(append(lines, line...), '\n')
	}
	require.NoError(c.t, os.WriteFile(filepath.Join(dir, ".fabrk", "events.jsonl"), lines, 0o600))
}

func TestReport(t *testing.T) {
	c := newTerminal(t)
	dir, quiet := c.project("one", rules), c.project("two", rules)
	c.call("add", dir, quiet)
	ago := func(hours int) time.Time { return time.Now().Add(-time.Duration(hours) * time.Hour) }
	c.report(dir, model.Report{
		Time: time.Now(), Paused: ago(1), Links: map[string]string{"a#1": "https://example.com/1"}, Usage: model.UsageReport{Used: 1.5, Max: 20},
		Questions: []model.QuestionReport{{ID: "k3m9x2p7q4ab", Rule: "implement", ItemID: "a#1", Name: "ui#1", Text: "A <or>\nB?", Asked: ago(2)}},
		Skipped:   []model.SkipReport{{ItemID: "a#5", Name: "ui#5", Since: ago(3)}},
		Verdicts: []model.Verdict{
			{Rule: "implement", ItemID: "a#1", Name: "ui#1", State: model.VerdictStuck, Why: "it is in the question"},
			{Rule: "implement", ItemID: "a#2", Name: "ui#2", State: model.VerdictStuck, Why: "failed 4 times"},
			{Rule: "close", ItemID: "a#3", Name: "ui#3", State: model.VerdictDone},
		},
	})
	end := func(hours int, reason string) model.Event {
		return model.Event{Time: ago(hours), Type: model.EventEnd, Rule: "close", Item: "a#3", Name: "ui#3", Reason: reason}
	}
	c.history(dir, end(30, "exit 7"), end(3, "exit 1"), end(2, "exit 0"), model.Event{Time: ago(1), Type: model.EventStart, Rule: "close", Item: "a#4", Name: "ui#4"})

	code, out, errOut := c.call("report")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "fabrk does not run")
	assert.Contains(t, out, "one\n  paused since ")
	assert.Regexp(t, `k3m9x2p7q4ab  ui#1  implement  asked .*\n      A <or>\n      B\?\n`, out)
	assert.Regexp(t, `STUCK, .*\n +- +ui#2 +implement +failed 4 times\n\n`, out, "a question is not there twice")
	assert.Regexp(t, `ENDED IN THE LAST 24H\n .* ui#3 +close +exit 0 \(2 runs\)\n\n  used in 24 hours: 1.50 of 20\n`, out)
	assert.Contains(t, out, "two\n  nothing happened, and nothing waits for you\n")

	_, out, _ = c.call("report", dir, "--json", "--since", "36h")
	var got summary
	require.NoError(t, json.Unmarshal([]byte(out), &got), out)
	require.Len(t, got.Projects, 1)
	assert.Equal(t, 3, got.Projects[0].Ended[0].Runs)
	assert.Equal(t, "https://example.com/1", got.Projects[0].Questions[0].URL)
	assert.Contains(t, out, `"running": []`)

	code, _, errOut = c.call("report", "--since", "0s")
	assert.Equal(t, 2, code, errOut)
	_, _, errOut = c.call("report", t.TempDir())
	assert.Contains(t, errOut, "is not added")
}
