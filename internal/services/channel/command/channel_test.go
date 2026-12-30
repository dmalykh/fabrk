package command

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

var question = model.Question{
	ID: "q1", Rule: "build", ItemID: "a", Link: "https://x/1", Item: []byte(`{"chat":7}`), Text: "A or \"B\"?\n$(id)", Asked: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
}

func channel(t *testing.T) (*Channel, model.Channel) {
	t.Helper()
	return New(slog.New(slog.DiscardHandler), Config{Environ: []string{"PATH=/usr/bin:/bin"}}),
		model.Channel{Name: "owner", Dir: t.TempDir(), Identity: model.Identity{Env: map[string]string{"TOKEN": "long-token"}}}
}

func TestSend(t *testing.T) {
	c, to := channel(t)
	to.Send = `cat > got; echo " $TOKEN-7 "`
	sent, err := c.Send(t.Context(), to, question)
	require.NoError(t, err)
	assert.Equal(t, "long-token-7", sent)
	got, err := os.ReadFile(filepath.Join(to.Dir, "got"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"q1","question":"A or \"B\"?\n$(id)","asked":"2026-01-02T03:04:05Z","rule":"build","name":"a","url":"https://x/1","item":{"chat":7},"sent":""}`, string(got))

	to.Send = "echo wrong long-token >&2; exit 3"
	_, err = c.Send(t.Context(), to, question)
	assert.EqualError(t, err, "send: exit status 3: wrong ***")
}

func TestReceive(t *testing.T) {
	c, to := channel(t)
	open := question
	open.Sent = "7"
	answers, err := c.Receive(t.Context(), to, []model.Question{open})
	require.NoError(t, err, "without a command nothing comes")
	assert.Empty(t, answers)

	to.Receive = `jq -c 'map({id, answer: ("to " + .sent)})'; echo '{"id":"q2","answer":"B"}'`
	answers, err = c.Receive(t.Context(), to, []model.Question{open})
	require.NoError(t, err)
	assert.Equal(t, []model.Answer{{ID: "q1", Text: "to 7"}, {ID: "q2", Text: "B"}}, answers)

	for command, problem := range map[string]string{
		"exit 1": "receive: exit status 1", "echo hello": "has to be JSON", `echo '[{"answer":"x"}]'`: "no id", `echo '"x"'`: "has to be JSON",
	} {
		to.Receive = command
		_, err = c.Receive(t.Context(), to, []model.Question{open})
		assert.ErrorContains(t, err, problem, command)
	}
	to.Receive = "cat >/dev/null"
	answers, err = c.Receive(t.Context(), to, []model.Question{open})
	require.NoError(t, err)
	assert.Empty(t, answers)
	assert.NoError(t, c.Close(t.Context(), to, open))
}

func TestRemind(t *testing.T) {
	c, to := channel(t)
	to.Send = `cat > got`
	open := question
	open.Sent = "7"
	require.NoError(t, c.Remind(t.Context(), to, open, 2))
	got, err := os.ReadFile(filepath.Join(to.Dir, "got"))
	require.NoError(t, err)
	assert.Contains(t, string(got), `"sent":"7","reminder":2`)
	to.Send = "exit 1"
	assert.ErrorContains(t, c.Remind(t.Context(), to, open, 1), "send a reminder: exit status 1")
}
