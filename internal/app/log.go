package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// plainAttrs are shown without their name, so the history reads like a table.
var plainAttrs = []string{"item", "rule", "reason"}

// lineHandler prints a log record as one line for people.
type lineHandler struct {
	mu    *sync.Mutex
	out   io.Writer
	attrs []slog.Attr
}

func newLineHandler(out io.Writer) *lineHandler { return &lineHandler{mu: &sync.Mutex{}, out: out} }

func (h *lineHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}

func (h *lineHandler) Handle(_ context.Context, record slog.Record) error {
	parts := []string{record.Time.Local().Format(time.TimeOnly)}
	add := func(attr slog.Attr) bool {
		switch {
		case attr.Key == "service":
		case attr.Key == "project", slices.Contains(plainAttrs, attr.Key):
			parts = append(parts, Clean(attr.Value.String()))
		default:
			parts = append(parts, attr.Key+"="+Clean(attr.Value.String()))
		}
		return true
	}
	for _, attr := range h.attrs {
		add(attr)
	}
	if record.Level > slog.LevelInfo {
		parts = append(parts, record.Level.String())
	}
	parts = append(parts, fmt.Sprintf("%-6s", record.Message))
	record.Attrs(add)

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.out, strings.Join(parts, "  ")+"\n")
	return err
}

func (h *lineHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &lineHandler{mu: h.mu, out: h.out, attrs: append(slices.Clone(h.attrs), attrs...)}
}

// WithGroup is not used by fabrk.
func (h *lineHandler) WithGroup(string) slog.Handler { return h }

// Clean makes a text one line without control characters, so it cannot change the terminal.
func Clean(text string) string {
	return strings.TrimSpace(strings.Map(func(char rune) rune {
		if unicode.IsPrint(char) {
			return char
		}
		return ' '
	}, text))
}
