package hcl

import (
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

func readDoc(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile("../../../../docs/configuration.md")
	require.NoError(t, err)
	return string(text)
}

func TestDocsNameEveryField(t *testing.T) {
	doc := readDoc(t)
	for heading, schema := range map[string]*hcl.BodySchema{
		"Top level": rootSchema, "`variable`": variableSchema, "`identity`": identitySchema, "`trigger`": triggerSchema, "`rule`": ruleSchema, "`channel`": channelSchema,
	} {
		section := regexp.MustCompile(`(?s)\n## ` + regexp.QuoteMeta(heading) + `\n(.*?)\n## `).FindStringSubmatch(doc)
		require.NotNil(t, section, heading)
		for _, attr := range schema.Attributes {
			assert.Contains(t, section[1], "\n| `"+attr.Name+"` |", heading)
		}
	}
}

// TestDocsFunctions computes every example of the table.
func TestDocsFunctions(t *testing.T) {
	compute := func(text string) cty.Value {
		expr, diags := hclsyntax.ParseExpression([]byte(text), "", hcl.InitialPos)
		require.False(t, diags.HasErrors(), text)
		value, diags := expr.Value(&hcl.EvalContext{Functions: functions})
		require.False(t, diags.HasErrors(), "%s: %s", text, diags)
		return value
	}
	documented := map[string]bool{}
	for _, row := range regexp.MustCompile("(?m)^\\| `(\\w+)` \\| `(.+?)` \\| `(.+?)`").FindAllStringSubmatch(readDoc(t), -1) {
		if _, known := functions[row[1]]; !known {
			continue
		}
		documented[row[1]] = true
		got, want := compute(row[2]), compute(row[3])
		if want.Type().IsTupleType() {
			var err error
			want, err = convert.Convert(want, cty.List(cty.String))
			require.NoError(t, err)
			got, err = convert.Convert(got, cty.List(cty.String))
			require.NoError(t, err, row[2])
		}
		assert.True(t, got.RawEquals(want), "%s = %#v", row[2], got)
	}
	for name := range functions {
		assert.True(t, documented[name], "%s is not in the table", name)
	}
}

func TestDocsExamples(t *testing.T) {
	examples := regexp.MustCompile("(?s)```hcl\n(.*?)```").FindAllStringSubmatch(readDoc(t), -1)
	require.NotEmpty(t, examples)
	for _, example := range examples {
		_, diags := hclparse.NewParser().ParseHCL([]byte(example[1]), "example.hcl")
		assert.False(t, diags.HasErrors(), "%s\n%s", diags, example[1])
	}

	dir := writeProject(t, map[string]string{"fabrk.hcl": examples[0][1]})
	cfg, err := load(t, dir, "FABRK_VAR_writer_token=w", "FABRK_VAR_reviewer_token=r")
	require.NoError(t, err)
	assert.Len(t, cfg.Rules, 2)
}
