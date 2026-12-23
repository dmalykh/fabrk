package core

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const module = "github.com/dmalykh/fabrk/"

// TestDependencyRule: dependencies point inward, and a service never knows another service.
func TestDependencyRule(t *testing.T) {
	root := filepath.Join("..", "..")
	checked := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".") && path != root {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		checked++
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if inner, ok := strings.CutPrefix(imported, module); ok {
				assert.True(t, allowed(filepath.ToSlash(relative), inner), "%s must not import %s", path, inner)
			}
		}
		return nil
	})
	require.NoError(t, err)
	assert.Positive(t, checked)
}

func allowed(from, to string) bool {
	switch {
	case from == "internal/core/model", strings.HasPrefix(from, "pkg/"):
		return false
	case from == "internal/core":
		return to == "internal/core/model"
	case strings.HasPrefix(from, "internal/services/"):
		return to == "internal/core" || to == "internal/core/model" || strings.HasPrefix(to, "pkg/")
	case from == "internal/app":
		return !strings.HasPrefix(to, "cmd/")
	case strings.HasPrefix(from, "cmd/"):
		return !strings.HasPrefix(to, "internal/services/")
	default:
		return true
	}
}

func TestAllowed(t *testing.T) {
	assert.False(t, allowed("internal/services/loop", "internal/services/engine"))
	assert.False(t, allowed("internal/core", "internal/services/engine"))
	assert.False(t, allowed("internal/core/model", "internal/core"))
	assert.False(t, allowed("cmd/fabrk", "internal/services/engine"))
	assert.True(t, allowed("internal/services/loop", "internal/core"))
	assert.True(t, allowed("internal/app", "internal/services/loop"))
}
