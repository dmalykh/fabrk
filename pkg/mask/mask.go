// Package mask hides secrets in everything that is written.
package mask

import (
	"cmp"
	"io"
	"slices"
	"strings"
	"sync"
)

// Writer replaces every secret with ***. A secret must be in one Write to be found.
type Writer struct {
	mu      sync.Mutex
	out     io.Writer
	secrets []string // the longest first, one can be a part of another
}

func NewWriter(out io.Writer) *Writer { return &Writer{out: out} }

// Add hides more secrets. Older ones stay hidden.
func (w *Writer) Add(secrets []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, secret := range secrets {
		if secret != "" && !slices.Contains(w.secrets, secret) {
			w.secrets = append(w.secrets, secret)
		}
	}
	slices.SortStableFunc(w.secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
}

func (w *Writer) Write(text []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	masked := string(text)
	for _, secret := range w.secrets {
		masked = strings.ReplaceAll(masked, secret, "***")
	}
	if _, err := io.WriteString(w.out, masked); err != nil {
		return 0, err
	}
	return len(text), nil
}
