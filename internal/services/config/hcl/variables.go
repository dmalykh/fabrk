package hcl

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/samber/lo"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/dmalykh/fabrk/internal/core/model"
)

const secretFile = "secret.vars"

var variableSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "default"}, {Name: "sensitive"}, {Name: "description"}}}

type variable struct {
	value     cty.Value
	sensitive bool
}

func (p *project) decodeVariables(blocks hcl.Blocks) map[string]variable {
	values := p.readSecretFile()
	variables := map[string]variable{}
	for _, block := range blocks {
		name := block.Labels[0]
		content, diags := block.Body.Content(variableSchema)
		p.report(diags)
		current := variable{value: cty.NilVal, sensitive: p.flag(content.Attributes["sensitive"])}

		fromFile, inFile := values[name]
		fromEnviron, inEnviron := lookupEnviron(p.environ, model.VariablePrefix+name)
		switch {
		case inFile:
			current.value = cty.StringVal(fromFile)
		case inEnviron:
			current.value = cty.StringVal(fromEnviron)
		case content.Attributes["default"] != nil:
			current.value, _ = p.constant(content.Attributes["default"])
		default:
			p.fail(block.DefRange, "variable %q has no value: set it in %s or in the environment as %s%s", name, secretFile, model.VariablePrefix, name)
		}
		if current.value == cty.NilVal {
			current.value = cty.DynamicVal
		}
		variables[name] = current
		delete(values, name)
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		p.report(hcl.Diagnostics{{Severity: hcl.DiagError, Summary: secretFile + ": " + name + " is not declared as a variable"}})
	}
	return variables
}

// readSecretFile returns the name = "value" lines of secret.vars.
func (p *project) readSecretFile() map[string]string {
	path := filepath.Join(p.dir, secretFile)
	problem := func(text string) {
		p.report(hcl.Diagnostics{{Severity: hcl.DiagError, Summary: secretFile + ": " + text}})
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		problem(err.Error())
		return nil
	}
	if info.Mode().Perm()&0o077 != 0 {
		problem("other users can read or change it, set its mode to 0600")
		return nil
	}
	text, err := os.ReadFile(path)
	if err != nil {
		problem(err.Error())
		return nil
	}
	file, diags := hclparse.NewParser().ParseHCL(text, secretFile)
	p.report(diags)
	if diags.HasErrors() {
		return nil
	}
	attrs, diags := file.Body.JustAttributes()
	p.report(diags)
	values := map[string]string{}
	for name, attr := range attrs {
		value, diags := attr.Expr.Value(nil)
		if !diags.HasErrors() && !value.IsNull() {
			if converted, err := convert.Convert(value, cty.String); err == nil {
				values[name] = converted.AsString()
				continue
			}
		}
		p.fail(attr.NameRange, "%s must be a text in quotes", name)
	}
	return values
}

func lookupEnviron(environ []string, name string) (string, bool) {
	entry, found := lo.Find(environ, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
	return strings.TrimPrefix(entry, name+"="), found
}

func (p *project) variableValues() map[string]cty.Value {
	values := lo.MapValues(p.variables, func(current variable, _ string) cty.Value { return current.value })
	return map[string]cty.Value{"var": cty.ObjectVal(values)}
}

func (p *project) secrets() []string {
	var secrets []string
	for _, name := range slices.Sorted(maps.Keys(p.variables)) {
		current := p.variables[name]
		if !current.sensitive || !current.value.IsKnown() || current.value.IsNull() {
			continue
		}
		if text, err := convert.Convert(current.value, cty.String); err == nil && text.AsString() != "" {
			secrets = append(secrets, text.AsString())
		}
	}
	return secrets
}

// refuseSecrets: command lines are visible to other programs.
func (p *project) refuseSecrets(attr *hcl.Attribute) {
	for _, traversal := range attr.Expr.Variables() {
		if traversal.RootName() != "var" {
			continue
		}
		name, ok := variableName(traversal)
		if !ok {
			p.fail(traversal.SourceRange(), "%s must name a variable, like var.name", attr.Name)
			continue
		}
		if p.variables[name].sensitive {
			p.fail(traversal.SourceRange(), "the sensitive variable %s cannot be used in %s, because other programs can see it; put it into the env of an identity", name, attr.Name)
		}
	}
}

func variableName(traversal hcl.Traversal) (string, bool) {
	if len(traversal) < 2 {
		return "", false
	}
	name, ok := traversal[1].(hcl.TraverseAttr)
	return name.Name, ok
}
