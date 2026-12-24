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

// Hide returns the text without the secrets.
func (w *Writer) Hide(text string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hide(text)
}

// minHalf is how many letters of a secret say something about it.
const minHalf = 4

// HideEnd hides the beginning of a secret at the end of a text that is still being written.
func (w *Writer) HideEnd(text string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, secret := range w.secrets {
		for length := min(len(secret)-1, len(text)); length >= minHalf; length-- {
			if strings.HasSuffix(text, secret[:length]) {
				return text[:len(text)-length] + "***"
			}
		}
	}
	return text
}

// Longest is the length of the longest secret.
func (w *Writer) Longest() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.secrets) == 0 {
		return 0
	}
	return len(w.secrets[0])
}

func (w *Writer) hide(text string) string {
	for _, secret := range w.secrets {
		text = strings.ReplaceAll(text, secret, "***")
	}
	return text
}

func (w *Writer) Write(text []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := io.WriteString(w.out, w.hide(string(text))); err != nil {
		return 0, err
	}
	return len(text), nil
}
