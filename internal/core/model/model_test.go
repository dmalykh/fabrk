package model

import (
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentityEnviron(t *testing.T) {
	base := []string{"PATH=/x", "FABRK_VAR_writer_token=s", "GH_TOKEN=mine"}
	identity := Identity{Name: "writer", Env: map[string]string{"GH_TOKEN": "w"}}

	got := identity.Environ(base)

	assert.ElementsMatch(t, []string{"PATH=/x", "GH_TOKEN=w"}, got)
	assert.Equal(t, "GH_TOKEN=mine", base[2], "the base is not changed")
}

func TestNewRunID(t *testing.T) {
	format := regexp.MustCompile(`^[a-z0-9]{12}$`)
	seen := map[string]bool{}
	for range 1000 {
		id := NewRunID()
		require.Regexp(t, format, id)
		seen[id] = true
	}
	assert.Len(t, seen, 1000)
}

func TestStateClone(t *testing.T) {
	original := State{
		Entries: map[string]map[string]Entry{"review": {"a": {Done: []string{"k1"}, Failures: 1}}},
		LastEnd: map[string]time.Time{"a": time.Unix(1, 0)},
		Handled: map[string]bool{"r1": true},
	}

	clone := original.Clone()
	clone.Entries["review"]["a"].Done[0] = "changed"
	clone.Entries["review"]["b"] = Entry{}
	clone.Entries["new"] = map[string]Entry{}
	clone.LastEnd["b"] = time.Unix(2, 0)
	clone.Handled["r2"] = true

	assert.Equal(t, State{
		Entries: map[string]map[string]Entry{"review": {"a": {Done: []string{"k1"}, Failures: 1}}},
		LastEnd: map[string]time.Time{"a": time.Unix(1, 0)},
		Handled: map[string]bool{"r1": true},
	}, original)
}

func TestStateCloneOfEmptyIsUsable(t *testing.T) {
	clone := State{}.Clone()
	assert.NotNil(t, clone.Entries)
	assert.NotNil(t, clone.LastEnd)
	assert.NotNil(t, clone.Handled)
}
