// Package realpath gives every directory one name.
package realpath

import (
	"fmt"
	"path/filepath"
)

// Resolve returns the absolute path without symlinks. Parts that do not exist stay as they are.
func Resolve(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	rest := ""
	for existing := absolute; ; existing = filepath.Dir(existing) {
		if resolved, err := filepath.EvalSymlinks(existing); err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if existing == filepath.Dir(existing) {
			return absolute, nil
		}
		rest = filepath.Join(filepath.Base(existing), rest)
	}
}
