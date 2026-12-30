package app

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLogLines(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(newLineHandler(&out)).With("project", "demo", "service", "loop")
	logger.Info("start", "item", "repo#1", "rule", "work", "reason", "as writer")
	logger.Info("end", "item", "a-longer-repo#123", "rule", "review", "reason", "1m11s")
	logger.Info("new", "item", "repo#2")
	logger.Error("a poll failed", "trigger", "prs", "error", "no\nnetwork")

	var got []string
	for line := range strings.Lines(out.String()) {
		assert.Regexp(t, `^\d\d:\d\d:\d\d  `, line)
		got = append(got, strings.TrimSuffix(line[10:], "\n"))
	}
	assert.Equal(t, []string{
		"demo  ▶ start     repo#1                work      as writer",
		"demo  ✓ end       a-longer-repo#123     review    1m11s",
		"demo  + new       repo#2",
		"demo  ERROR  a poll failed  trigger=prs  error=no network",
	}, got)
}

func TestName(t *testing.T) {
	for dir, want := range map[string]string{"/work/demo": "demo", "/work/demo/.fabrk": "demo", "/.fabrk": ".fabrk"} {
		assert.Equal(t, want, nameOf(dir), dir)
	}
}

func TestLogColumnsStayInLine(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(newLineHandler(&out))
	for message := range symbols {
		log.Info(message, "item", "repo#1", "rule", "work", "reason", "x")
	}
	for line := range strings.Lines(out.String()) {
		assert.Contains(t, line[len("18:00:00"):], "  repo#1                work      x\n")
		assert.Equal(t, 22, len([]rune(line[:strings.Index(line, "repo#1")])), line)
	}
}
