package manual

import (
	"os"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocsNameEveryField(t *testing.T) {
	text, err := os.ReadFile("../../../../docs/manual.md")
	require.NoError(t, err)
	for _, field := range reflect.VisibleFields(reflect.TypeFor[task]()) {
		assert.Contains(t, string(text), "\n| `"+field.Tag.Get("json")+"` |")
	}
}
