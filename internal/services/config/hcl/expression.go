package hcl

import (
	"errors"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/tryfunc"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"

	"github.com/dmalykh/fabrk/internal/core/model"
)

var functions = map[string]function.Function{
	"contains": stdlib.ContainsFunc,
	"lookup":   stdlib.LookupFunc,
	"length":   stdlib.LengthFunc,
	"join":     stdlib.JoinFunc,
	"split":    stdlib.SplitFunc,
	"lower":    stdlib.LowerFunc,
	"upper":    stdlib.UpperFunc,
	"replace":  stdlib.ReplaceFunc,
	"regex":    stdlib.RegexFunc,
	"coalesce": stdlib.CoalesceFunc,
	"values":   stdlib.ValuesFunc,
	"try":      tryfunc.TryFunc,
	"can":      tryfunc.CanFunc,
}

// usage says what an expression may use and what it is for.
type usage struct {
	item    bool // may use item
	run     bool // may use run.id
	command bool // becomes part of a command
	path    bool // is a directory
}

type condition struct{ expr hcl.Expression }

func (c *condition) Match(model.Item) (bool, error)  { return false, errors.New("not implemented") }
func (c *condition) Explain(model.Item) []model.Part { return nil }

type template struct{ expr hcl.Expression }

func (t *template) Render(model.Item, string) (string, error) {
	return "", errors.New("not implemented")
}

func (p *project) condition(attr *hcl.Attribute) model.Condition {
	if attr == nil || !p.check(attr, usage{item: true}, cty.Bool) {
		return nil
	}
	return &condition{expr: attr.Expr}
}

func (p *project) template(attr *hcl.Attribute, use usage) model.Template {
	if attr == nil {
		return nil
	}
	if use.command {
		p.refuseSecrets(attr)
	}
	if !p.check(attr, use, cty.String) {
		return nil
	}
	return &template{expr: attr.Expr}
}

// checkNames reports names that do not exist here.
func (p *project) checkNames(attr *hcl.Attribute, use usage) bool {
	ok := true
	for _, traversal := range attr.Expr.Variables() {
		root := traversal.RootName()
		if root == "var" {
			if name, isName := variableName(traversal); isName {
				if _, known := p.variables[name]; !known {
					p.fail(traversal.SourceRange(), "var.%s is not defined", name)
					ok = false
				}
			}
			continue
		}
		allowed := []string{}
		if use.item {
			allowed = append(allowed, "item")
		}
		if use.run {
			allowed = append(allowed, "run")
		}
		if !slices.Contains(allowed, root) {
			p.fail(traversal.SourceRange(), "%s cannot be used in %s", root, attr.Name)
			ok = false
		}
	}
	return ok
}

// check evaluates the expression with an unknown item, which finds wrong functions and types.
func (p *project) check(attr *hcl.Attribute, use usage, want cty.Type) bool {
	if !p.checkNames(attr, use) {
		return false
	}
	variables := p.variableValues()
	variables["item"] = cty.DynamicVal
	variables["run"] = cty.ObjectVal(map[string]cty.Value{"id": cty.UnknownVal(cty.String)})
	value, diags := attr.Expr.Value(&hcl.EvalContext{Variables: variables, Functions: functions})
	p.report(diags)
	if diags.HasErrors() {
		return false
	}
	if _, err := convert.Convert(value, want); err != nil {
		p.fail(attr.Expr.Range(), "%s must be a %s", attr.Name, want.FriendlyName())
		return false
	}
	return true
}
