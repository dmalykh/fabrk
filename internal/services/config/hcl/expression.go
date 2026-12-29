package hcl

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/tryfunc"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/samber/lo"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/mask"
)

const maxValueLength = 200

// safePattern: an item value in a command can never become a command itself. At its start, # would begin a comment and - an option.
var safePattern = regexp.MustCompile(`^([A-Za-z0-9._:/@][A-Za-z0-9._:/#@-]*)?$`)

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
	"alltrue":  allTrue,
	"anytrue":  anyTrue,
}

// usage says what an expression may use and what it is for.
type usage struct {
	item    bool // may use item
	run     bool // may use run.id
	runs    bool // may use the outcomes of other rules
	each    bool // may use the entry of for_each
	command bool // becomes part of a command
	path    bool // is a directory
}

// condition is a true or false expression about an item.
type condition struct {
	expr      hcl.Expression
	variables map[string]cty.Value
	source    []byte       // the file it is written in
	hidden    *mask.Writer // the secrets
}

// hiding finds the secrets also inside of JSON.
func hiding(secrets []string) *mask.Writer {
	hidden := mask.NewWriter(io.Discard)
	hidden.Add(secrets)
	hidden.Add(lo.FilterMap(secrets, func(secret string, _ int) (string, bool) {
		encoded, err := json.Marshal(secret)
		return strings.TrimSuffix(strings.TrimPrefix(readable(encoded), `"`), `"`), err == nil
	}))
	return hidden
}

// shown is a value for people. A secret is hidden before the value is cut, because nobody finds a part of it later.
func (c *condition) shown(value string) string { return cut(printable(c.hidden.Hide(value))) }

// readable is JSON without the escapes that only matter in HTML.
func readable(encoded []byte) string {
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(encoded))
}

func (c *condition) Match(item model.Item) (bool, error) {
	variables, err := withItem(c.variables, item)
	if err != nil {
		return false, err
	}
	return isTrue(c.expr, variables)
}

func (c *condition) Explain(item model.Item) []model.Part {
	variables, err := withItem(c.variables, item)
	if err != nil {
		return []model.Part{{Text: err.Error()}}
	}
	return lo.Map(splitAnd(c.expr), func(expr hcl.Expression, _ int) model.Part {
		text := oneLine(expr.Range(), c.source)
		ok, err := isTrue(expr, variables)
		if err != nil {
			return model.Part{Text: text + "   [" + printable(c.hidden.Hide(err.Error())) + "]"}
		}
		if values := c.itemValues(expr, variables); len(values) > 0 {
			text += "   [" + strings.Join(values, ", ") + "]"
		}
		return model.Part{OK: ok, Text: text}
	})
}

func isTrue(expr hcl.Expression, variables map[string]cty.Value) (bool, error) {
	value, err := compute(expr, variables)
	if err != nil {
		return false, err
	}
	result, err := convert.Convert(value, cty.Bool)
	if err != nil {
		return false, fmt.Errorf("the result is not true or false: %w", err)
	}
	return result.IsKnown() && result.True(), nil // unknown: it needs the result of a run that did not finish yet
}

// splitAnd returns the parts between && at the top level.
func splitAnd(expr hcl.Expression) []hcl.Expression {
	switch current := expr.(type) {
	case *hclsyntax.ParenthesesExpr:
		return splitAnd(current.Expression)
	case *hclsyntax.BinaryOpExpr:
		if current.Op == hclsyntax.OpLogicalAnd {
			return append(splitAnd(current.LHS), splitAnd(current.RHS)...)
		}
	}
	return []hcl.Expression{expr}
}

// itemValues returns the values of item and runs that the expression uses, each one once. Values of var may be secret.
func (c *condition) itemValues(expr hcl.Expression, variables map[string]cty.Value) []string {
	var values []string
	for _, traversal := range expr.Variables() {
		if traversal.RootName() == "runs" {
			if text := c.runsText(traversal, variables); text != "" {
				values = append(values, text)
			}
			continue
		}
		if traversal.RootName() != "item" {
			continue
		}
		value, diags := traversal.TraverseAbs(&hcl.EvalContext{Variables: variables})
		if diags.HasErrors() {
			continue
		}
		encoded, err := ctyjson.Marshal(value, value.Type())
		if err != nil {
			continue
		}
		values = append(values, oneLine(traversal.SourceRange(), c.source)+" = "+c.shown(readable(encoded)))
	}
	return lo.Uniq(values)
}

// printable escapes characters that could change the terminal.
func printable(text string) string {
	var result strings.Builder
	for _, char := range text {
		if unicode.IsPrint(char) {
			result.WriteRune(char)
			continue
		}
		result.WriteString(strings.Trim(strconv.QuoteRuneToASCII(char), "'"))
	}
	return result.String()
}

func cut(text string) string {
	if chars := []rune(text); len(chars) > maxValueLength {
		return string(chars[:maxValueLength]) + "..."
	}
	return text
}

// template is a text with values of the item and the run.
type template struct {
	expr      hcl.Expression
	variables map[string]cty.Value
	source    []byte
	safe      bool   // values of the item become part of a command
	dir       string // set for a path: where a relative one starts
	home      string
}

func (t *template) Render(item model.Item, runID string) (string, error) {
	variables, err := withItem(t.variables, item)
	if err != nil {
		return "", err
	}
	variables["run"] = cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal(runID)})
	if t.safe {
		if err := t.refuseUnsafe(variables); err != nil {
			return "", err
		}
	}
	value, err := evaluate(t.expr, variables)
	if err != nil {
		return "", err
	}
	text, err := convert.Convert(value, cty.String)
	if err != nil {
		return "", fmt.Errorf("the result is not a text: %w", err)
	}
	if t.dir != "" {
		return t.absolute(text.AsString()), nil
	}
	return text.AsString(), nil
}

func (t *template) absolute(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = t.home + path[1:]
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(t.dir, path)
}

// refuseUnsafe checks every value of the item that the expression uses, not the result:
// the text written in the HCL itself is free.
func (t *template) refuseUnsafe(variables map[string]cty.Value) error {
	for _, traversal := range t.expr.Variables() {
		if root := traversal.RootName(); root != "item" && root != "runs" {
			continue
		}
		value, diags := traversal.TraverseAbs(&hcl.EvalContext{Variables: variables})
		if diags.HasErrors() {
			continue // the expression cannot get this value either
		}
		if !isSafe(value) {
			return fmt.Errorf("%s: %w", oneLine(traversal.SourceRange(), t.source), core.ErrUnsafeValue)
		}
	}
	return nil
}

func isSafe(value cty.Value) bool {
	if value.IsNull() || !value.IsKnown() {
		return true
	}
	if value.Type() == cty.String {
		return safePattern.MatchString(value.AsString())
	}
	if !value.CanIterateElements() {
		return true
	}
	for key, element := range value.Elements() {
		if !isSafe(key) || !isSafe(element) {
			return false
		}
	}
	return true
}

// evaluate returns a value that is known.
func evaluate(expr hcl.Expression, variables map[string]cty.Value) (cty.Value, error) {
	value, err := compute(expr, variables)
	if err != nil {
		return cty.NilVal, err
	}
	if !value.IsWhollyKnown() {
		return cty.NilVal, errors.New("it needs the result of a run that did not finish yet")
	}
	return value, nil
}

func compute(expr hcl.Expression, variables map[string]cty.Value) (cty.Value, error) {
	value, diags := expr.Value(&hcl.EvalContext{Variables: variables, Functions: functions})
	for _, diag := range diags {
		if diag.Severity == hcl.DiagError {
			return cty.NilVal, errors.New(describe(diag))
		}
	}
	if value.IsNull() {
		return cty.NilVal, errors.New("the result has no value")
	}
	return value, nil
}

// withItem returns a copy of variables with the item and the outcomes of the other rules in it.
func withItem(variables map[string]cty.Value, item model.Item) (map[string]cty.Value, error) {
	itemType, err := ctyjson.ImpliedType(item.Raw)
	if err != nil {
		return nil, fmt.Errorf("read the item: %w", err)
	}
	value, err := ctyjson.Unmarshal(item.Raw, itemType)
	if err != nil {
		return nil, fmt.Errorf("read the item: %w", err)
	}
	result := maps.Clone(variables)
	result["item"] = value
	if item.Runs != nil {
		if result["runs"], err = runsValue(item.Runs); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (p *project) condition(attr *hcl.Attribute, use usage) model.Condition {
	if attr == nil || !p.check(attr, use, cty.Bool) {
		return nil
	}
	return &condition{expr: attr.Expr, variables: p.ruleValues(), source: p.sources[attr.Range.Filename], hidden: hiding(p.secrets())}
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
	result := &template{expr: attr.Expr, variables: p.ruleValues(), source: p.sources[attr.Range.Filename], safe: use.command}
	if use.path {
		result.dir = p.dir
		result.home, _ = lookupEnviron(p.environ, "HOME")
	}
	return result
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
		if use.each && p.each != cty.NilVal {
			allowed = append(allowed, "each")
		}
		if use.runs && root == "runs" {
			ok = p.checkRuns(traversal) && ok
			continue
		}
		if use.each && root == "each" && p.each == cty.NilVal {
			p.fail(traversal.SourceRange(), "each needs for_each in the same rule")
			ok = false
			continue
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
	variables := p.ruleValues()
	variables["item"] = cty.DynamicVal
	variables["runs"] = p.possibleRuns()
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
