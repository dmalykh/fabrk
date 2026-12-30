package integration

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/internal/services/config/hcl"
	"github.com/dmalykh/fabrk/internal/services/engine"
)

type fields map[string]any

// flow walks through the example of the spec with the real configuration and the real engine, without processes.
type flow struct {
	t      *testing.T
	in     model.Snapshot
	engine core.Engine
	issue  fields
	pr     fields
}

func specExample(t *testing.T) model.Config {
	t.Helper()
	spec, err := os.ReadFile("../../docs/spec.md")
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(spec), "```hcl\n")
	require.True(t, found)
	example, _, _ := strings.Cut(rest, "```")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "fabrk.hcl"), []byte(example), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secret.vars"), []byte("writer_token = \"w\"\nreviewer_token = \"r\"\n"), 0o600))
	logger := slog.New(slog.DiscardHandler)
	cfg, err := hcl.New(logger, app.Drivers(logger, nil), app.ChannelDrivers(logger, nil), hcl.Config{Environ: []string{"HOME=/home/me"}}).Load(t.Context(), dir)
	require.NoError(t, err)
	return cfg
}

// step polls the changed items, waits until everything settled, and ends what started.
func (f *flow) step(name string, change func(), want ...string) {
	f.t.Helper()
	change()
	var started []string
	for range 2 {
		f.in.Now = f.in.Now.Add(3 * time.Minute)
		f.in.Polls = map[string]model.Poll{"issues": f.poll(f.issue), "prs": f.poll(f.pr)}
		decision := f.engine.Decide(f.in)
		f.in.State = decision.State
		for _, action := range decision.Actions {
			require.Equal(f.t, model.ActionStart, action.Kind, "%s: %s", name, action.Reason)
			started = append(started, action.Rule.Name+"/"+action.Key)
			f.in.Now = f.in.Now.Add(time.Minute)
			if action.Rule.DoneWhen != nil {
				f.issue["pr"] = "open" // the writer marked the PR ready
			}
			run := model.Run{ID: model.NewRunID(), Rule: action.Rule.Name, ItemID: action.Item.ID, Key: action.Key}
			f.in.State = f.engine.Finish(f.in, run, model.RunStatus{State: model.RunExited}).State
		}
	}
	assert.Equal(f.t, want, started, name)
}

func (f *flow) poll(values fields) model.Poll {
	poll := model.Poll{Started: f.in.Now, OK: true}
	if values != nil {
		raw, err := json.Marshal(values)
		require.NoError(f.t, err)
		poll.Items = []model.Item{{ID: values["url"].(string), Raw: raw}}
	}
	return poll
}

func TestSpecExample(t *testing.T) {
	const issue, pr = "https://github.com/my-org/a/issues/50", "https://github.com/my-org/a/pull/80"
	f := &flow{
		t: t, engine: engine.New(), in: model.Snapshot{Config: specExample(t), Now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)},
		issue: fields{"url": issue, "labels": []string{}, "blocked_by": []string{}, "pr": "none"},
	}
	reviewed := func() { f.pr["needs_review"] = false }
	commit := func(sha string, needsReview bool) {
		f.pr["head_sha"], f.pr["needs_review"], f.pr["unanswered"], f.pr["ci"] = sha, needsReview, 0, "PENDING"
	}
	comment := func(id string) {
		reviewed()
		f.pr["unanswered"], f.pr["last_comment_id"] = 1, id
	}

	f.step("no label yet", func() {})
	f.step("1 the label ready", func() { f.issue["labels"] = []string{"ready"} }, "implement/"+issue)
	f.step("3 commit A", func() {
		f.pr = fields{"url": pr, "last_comment_id": "", "last_reply_at": ""}
		commit("A", true)
	}, "review/A ")
	f.step("4 comments", func() { comment("c2") }, "answer-review/c2")
	f.step("5 commit B", func() { commit("B", true) }, "review/B ")
	f.step("6 a comment", func() { comment("c3") }, "answer-review/c3")
	f.step("7 commit C", func() { commit("C", true) }, "review/C ")
	f.step("8 approved, CI is red", func() {
		reviewed()
		f.pr["ci"] = "FAILURE"
	}, "fix-ci/C")
	f.step("9 commit D", func() { commit("D", true) }, "review/D ")
	f.step("10 approved and green", func() {
		reviewed()
		f.pr["ci"] = "SUCCESS"
	})
	f.step("Update branch", func() { commit("E", false) })
	f.step("11 merged", func() {
		f.pr = nil
		f.issue["pr"] = "merged"
	}, "close-issue/"+issue)
	f.step("closed", func() { f.issue = nil })
}
