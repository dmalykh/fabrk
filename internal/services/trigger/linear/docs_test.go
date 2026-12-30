package linear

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
	text, err := os.ReadFile("../../../../docs/linear.md")
	require.NoError(t, err)
	sections := strings.Split(string(text), "\n## ")
	for title, value := range map[string]any{"# The `linear` driver": settings{}, "Fields of an issue": issue{}, "Fields of a project": project{}} {
		section, found := lo.Find(sections, func(section string) bool { return strings.HasPrefix(section, title+"\n") })
		require.True(t, found, title)
		for _, field := range reflect.VisibleFields(reflect.TypeOf(value)) {
			assert.Contains(t, section, "`"+field.Tag.Get("json")+"`", title)
		}
	}
}
