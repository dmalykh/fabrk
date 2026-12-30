package shell

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // on macOS it is behind a link
	require.NoError(t, err)
	command := Command{Dir: dir, Environ: []string{"PATH=/usr/bin:/bin", "WHO=me"}, Timeout: time.Minute, Private: map[string]string{"A": "long-secret", "B": "on"}}
	command.Text, command.Input = `echo "$WHO $PWD $(cat)"`, strings.NewReader("in")
	output, err := command.Run(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "me "+dir+" in\n", string(output))

	command.Text = `echo "it is long-secret or on" >&2; false | cat`
	_, err = command.Run(t.Context())
	assert.EqualError(t, err, "exit status 1: it is *** or on")

	command.Text, command.Timeout = "sleep 60", 50*time.Millisecond
	_, err = command.Run(t.Context())
	assert.EqualError(t, err, "the command took longer than 50ms")
}
