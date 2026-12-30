package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An upgrade with Homebrew: another file behind the same link, and the one that runs is deleted.
func TestNewVersionTakesOver(t *testing.T) {
	w := newWorld(t)
	w.project("p", rule("work", "writer", claude("work")), `[{"id":"a"}]`)
	w.fabrk("add", "p")
	w.hold()
	text, err := os.ReadFile(fabrk)
	require.NoError(t, err)
	installed := func(name string) string { return filepath.Join(w.root, name) }
	for _, name := range []string{"old", "new"} {
		require.NoError(t, os.WriteFile(installed(name), text, 0o700))
	}
	link := installed("fabrk")
	require.NoError(t, os.Link(installed("old"), link))
	lock := func() string {
		text, _ := os.ReadFile(filepath.Join(w.root, ".fabrk", "service.lock"))
		return string(text)
	}
	log := func() string {
		text, _ := os.ReadFile(filepath.Join(w.root, ".fabrk", "service.log"))
		return string(text)
	}

	t.Cleanup(func() {
		_ = w.command(fabrk, "stop").Run()
		w.endRuns()
	})
	require.NoError(t, w.command(link, "start").Run())
	w.waitLog("start", 1)
	before := lock()

	require.NoError(t, os.Rename(installed("new"), link))
	require.NoError(t, os.Remove(installed("old")))
	w.eventually(func() bool { return strings.Count(log(), "p: 1 trigger") == 2 })
	assert.Contains(t, log(), "the new version takes over")
	assert.Equal(t, before, lock(), "it is the same process")

	w.letGo()
	w.waitLog("end", 1)
	w.waitHistory("p", "exit 0")
	assert.Len(t, w.log("start"), 1, "the command that ran was taken over")
}
