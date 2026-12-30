package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// plainAttrs are shown without their name, so the history reads like a table.
var plainAttrs = []string{"item", "rule", "reason"}

// symbols are the messages about an item. They are shown as a table: symbol, message, item, rule, reason.
var symbols = map[string]string{
	"trigger": "·", "new": "+", "queued": "…", "settling": "…", "start": "▶", "end": "✓", "failed": "✗", "stuck": "!", "error": "!", "reload": "↻", "retry": "↻", "now": "»", "asks": "?", "answered": "↩",
	"done": "✓", "skip": "-", "unskip": "+", "pause": "‖", "resume": "▶",
}

// widths of the columns message, item and rule.
var widths = []int{10, 22, 10}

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
	if symbol, known := symbols[record.Message]; known {
		parts = append(parts, symbol+" "+table(record))
	} else {
		parts = append(parts, record.Message)
		record.Attrs(add)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.out, strings.Join(parts, "  ")+"\n")
	return err
}

func table(record slog.Record) string {
	cells := map[string]string{}
	record.Attrs(func(attr slog.Attr) bool {
		cells[attr.Key] = Clean(attr.Value.String())
		return true
	})
	row := ""
	for index, cell := range []string{record.Message, cells["item"], cells["rule"]} {
		if cell == "" {
			continue
		}
		row += fmt.Sprintf("%-*s", widths[index], cell)
		if !strings.HasSuffix(row, " ") {
			row += "  "
		}
	}
	return strings.TrimSpace(row + cells["reason"])
}

func (h *lineHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &lineHandler{mu: h.mu, out: h.out, attrs: append(slices.Clone(h.attrs), attrs...)}
}

// WithGroup is not used by fabrk.
func (h *lineHandler) WithGroup(string) slog.Handler { return h }

// escapes are the codes that programs send to a terminal: colors, cursor moves, titles.
var escapes = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\^_])`)

// CleanLines keeps the lines of a text, but nothing that can change the terminal.
func CleanLines(text string) string {
	text = strings.ReplaceAll(escapes.ReplaceAllString(text, ""), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		line = line[strings.LastIndexByte(line, '\r')+1:] // a progress bar writes over itself
		lines[index] = strings.Map(printable, strings.ReplaceAll(line, "\t", "    "))
	}
	return strings.Join(lines, "\n")
}

func printable(char rune) rune {
	if unicode.IsPrint(char) {
		return char
	}
	return ' '
}

// Clean makes a text one line without control characters, so it cannot change the terminal.
func Clean(text string) string {
	return strings.TrimSpace(strings.Map(printable, escapes.ReplaceAllString(text, "")))
}
