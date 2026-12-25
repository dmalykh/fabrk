package github

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocsNameEveryField(t *testing.T) {
	text, err := os.ReadFile("../../../../docs/github.md")
	require.NoError(t, err)
	sections := strings.Split(string(text), "\n## ")
	for title, value := range map[string]any{"# The `github` driver": settings{}, "Fields of an issue": issue{}, "Fields of a PR": pr{}} {
		section, found := lo.Find(sections, func(section string) bool { return strings.HasPrefix(section, title+"\n") })
		require.True(t, found, title)
		for _, field := range reflect.VisibleFields(reflect.TypeOf(value)) {
			if field.Anonymous || !field.IsExported() {
				continue // not in the JSON; the fields of an embedded struct follow
			}
			assert.Contains(t, section, "`"+field.Tag.Get("json")+"`", title)
		}
	}
}
