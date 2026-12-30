package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const manualRules = `
identity "me" {}
trigger "tasks" {
  driver   = "manual"
  identity = identity.me
  every    = "1h"
}
rule "do" {
  trigger  = trigger.tasks
  identity = identity.me
  workdir  = "."
  run      = "echo done"
}
`

func taskFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, ".fabrk", "tasks", "*", "*.json"))
	require.NoError(t, err)
	return files
}

func TestTaskAddAndRemove(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", manualRules)
	c.call("add", dir, c.project("two", rules), c.project("three", manualRules+"wrong = 1"))

	code, out, errOut := c.call("task", "Fix the login")
	require.Equal(t, 0, code, errOut)
	assert.Regexp(t, `^task-[a-z0-9]{12} added to one/tasks\nfabrk does not run`, out)
	id := regexp.MustCompile(`task-\w+`).FindString(out)
	files := taskFiles(t, dir)
	require.Len(t, files, 1)
	text, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(text), `"title": "Fix the login"`)

	_, out, _ = c.call("plan", dir)
	assert.Regexp(t, `do +`+id+` +`+id+` +start`, out)

	code, _, errOut = c.call("task", "remove", "task-nope")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "task-nope: task not found")
	code, out, _ = c.call("task", "remove", id)
	assert.Equal(t, 0, code)
	assert.Contains(t, out, id+" removed from one/tasks")
	assert.Empty(t, taskFiles(t, dir))
}

func TestTaskNeedsOneSource(t *testing.T) {
	c := newTerminal(t)
	second := strings.ReplaceAll(manualRules[strings.Index(manualRules, "trigger"):strings.Index(manualRules, "rule")], "tasks", "later")
	dir, two := c.project("one", manualRules+second), c.project("two", manualRules)
	c.call("add", dir, two)

	code, _, errOut := c.call("task", "Fix it")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "3 triggers take tasks")
	assert.Contains(t, errOut, "--dir "+dir+" --trigger later")
	assert.Empty(t, taskFiles(t, dir))

	code, out, errOut := c.call("task", "Fix it", "--dir", dir, "--trigger", "later")
	assert.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "one/later")
	assert.Contains(t, out, "no rule uses this trigger")
	code, out, _ = c.call("task", "--dir", two, "--", "--dir is ignored")
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "two/tasks")
}

func TestTaskMistakes(t *testing.T) {
	c := newTerminal(t)
	dir := c.project("one", rules)
	for want, args := range map[string][]string{
		"no directories added yet":        {"task", "Fix it"},
		"write what to do":                {"task"},
		"wrong usage: write":              {"task", "remove"},
		"in quotes":                       {"task", "Fix", "the", "login"},
		`no trigger takes tasks`:          {"task", "Fix it", "--dir", dir},
		`no trigger issues takes tasks`:   {"task", "Fix it", "--dir", dir, "--trigger", "issues"},
		"flag provided but not defined: ": {"task", "Fix it", "--no"},
	} {
		code, _, errOut := c.call(args...)
		assert.NotEqual(t, 0, code, args)
		assert.Contains(t, errOut, want)
	}
}
