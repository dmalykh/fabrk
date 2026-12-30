package hcl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/samber/lo"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// runsVariable is how a command reads the outcomes of other rules.
const runsVariable = "FABRK_RUNS"

var (
	outlineSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "trigger"}, {Name: "for_each"}, {Name: "when"}, {Name: "done_when"}, {Name: "run"}, {Name: "stop"}, {Name: "workdir"}, {Name: "question"}, {Name: "result"}}}

	allTrue = every("Returns true when all are true, also when there are none.", true)
	anyTrue = every("Returns true when at least one is true.", false)
)

// every makes alltrue and anytrue: the first element that is not usual decides.
func every(description string, usual bool) function.Function {
	return function.New(&function.Spec{
		Description: description,
		Params:      []function.Parameter{{Name: "list", Type: cty.List(cty.Bool)}},
		Type:        function.StaticReturnType(cty.Bool),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			result := cty.BoolVal(usual)
			for _, element := range args[0].AsValueSlice() {
				switch {
				case element.IsNull():
					return cty.NilVal, function.NewArgErrorf(0, "it has an empty value")
				case !element.IsKnown():
					result = cty.UnknownVal(cty.Bool)
				case element.True() != usual:
					return cty.BoolVal(!usual), nil
				}
			}
			return result, nil
		},
	})
}

// ruleOutline is what other rules must know about a rule.
type ruleOutline struct {
	trigger string
	entries []entry  // one without a key when there is no for_each
	results bool     // it uses what other rules printed
	fields  []string // of its own result, empty when it says nothing about them
}

// entry is one of for_each.
type entry struct {
	key  string
	each cty.Value
	text string // for people
}

func (p *project) outlines(blocks hcl.Blocks) map[string]ruleOutline {
	outlines := map[string]ruleOutline{}
	for _, block := range blocks {
		content, _, _ := block.Body.PartialContent(outlineSchema) // decodeRule reports the mistakes
		attrs := content.Attributes
		outline := ruleOutline{trigger: p.reference(attrs["trigger"], "trigger"), entries: p.entries(attrs["for_each"])}
		outline.fields = p.fields(attrs["result"])
		for _, attr := range attrs {
			outline.results = outline.results || strings.Contains(p.longText(attr), runsVariable) ||
				slices.ContainsFunc(attr.Expr.Variables(), func(traversal hcl.Traversal) bool { return traversal.RootName() == "runs" })
		}
		outlines[block.Labels[0]] = outline
	}
	return outlines
}

// entries reads for_each: a map, or a list of texts where each text is the key and the value.
func (p *project) entries(attr *hcl.Attribute) []entry {
	if attr == nil {
		return []entry{{each: cty.NilVal}}
	}
	unknown := []entry{{each: eachValue(cty.UnknownVal(cty.String), cty.DynamicVal)}} // so that the rest of the rule is checked too
	p.refuseSecrets(attr)
	value, ok := p.constant(attr)
	if !ok {
		return unknown
	}
	if !value.CanIterateElements() {
		p.fail(attr.Range, "for_each must be a map, or a list of texts")
		return unknown
	}
	isMap := value.Type().IsObjectType() || value.Type().IsMapType()
	var entries []entry
	for key, element := range value.Elements() {
		if !isMap {
			key = element
		}
		name, err := convert.Convert(key, cty.String)
		if err != nil || name.IsNull() {
			p.fail(attr.Range, "for_each must be a map, or a list of texts")
			return unknown
		}
		if !namePattern.MatchString(name.AsString()) {
			p.fail(attr.Range, "for_each: the name %q may contain only letters, digits, _ and -", name.AsString())
			return unknown
		}
		text, err := ctyjson.Marshal(element, element.Type())
		if err != nil {
			p.fail(attr.Range, "for_each: %s", err)
			return unknown
		}
		entries = append(entries, entry{key: name.AsString(), each: eachValue(name, element), text: readable(text)})
	}
	if len(entries) == 0 {
		p.fail(attr.Range, "for_each needs at least one entry")
		return unknown
	}
	if double := lo.FindDuplicates(lo.Map(entries, func(entry entry, _ int) string { return entry.key })); len(double) > 0 {
		p.fail(attr.Range, "for_each has %q more than once", double[0])
	}
	return entries
}

func eachValue(key, value cty.Value) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{"key": key, "value": value})
}

// decodeEntries makes one rule for each entry of for_each, or only one without it.
func (p *project) decodeEntries(block *hcl.Block, names map[string]bool) []model.Rule {
	name := block.Labels[0]
	outline := p.rules[name]
	results := lo.SomeBy(lo.Values(p.rules), func(other ruleOutline) bool { return other.results && other.trigger == outline.trigger })
	defer func() { p.current, p.each = "", cty.NilVal }()
	return lo.Map(outline.entries, func(entry entry, _ int) model.Rule {
		p.current, p.each = name, entry.each
		rule := p.decodeRule(block, names)
		rule.Results = results
		if entry.key != "" {
			rule.Name, rule.Text.Each = model.EntryRule(name, entry.key), entry.text
		}
		return rule
	})
}

// ruleValues are the variables, and each inside of a rule with for_each.
func (p *project) ruleValues() map[string]cty.Value {
	values := p.variableValues()
	if p.each != cty.NilVal {
		values["each"] = p.each
	}
	return values
}

// checkRuns looks at the name after runs.
func (p *project) checkRuns(traversal hcl.Traversal) bool {
	if len(traversal) < 2 {
		return true // all of them
	}
	name := stepName(traversal[1])
	other, known := p.rules[name]
	switch {
	case !known:
		p.fail(traversal.SourceRange(), "runs.%s: there is no such rule", name)
	case name == p.current:
		p.fail(traversal.SourceRange(), "runs.%s: a rule cannot use its own runs", name)
	case other.trigger != p.rules[p.current].trigger:
		p.fail(traversal.SourceRange(), "runs.%s: the rule %s has another trigger, so it never works on the same item", name, name)
	default:
		return true
	}
	return false
}

// fields reads the names that the result of a rule must have.
func (p *project) fields(attr *hcl.Attribute) []string {
	if attr == nil {
		return nil
	}
	value, ok := p.constant(attr)
	if !ok {
		return nil
	}
	var fields []string
	if list, err := convert.Convert(value, cty.List(cty.String)); err == nil && !list.IsNull() {
		fields = lo.Map(list.AsValueSlice(), func(name cty.Value, _ int) string {
			if name.IsNull() {
				return ""
			}
			return name.AsString()
		})
	}
	if len(fields) == 0 || slices.Contains(fields, "") {
		p.fail(attr.Range, "result must be a list with at least one name of a field, for example [\"verdict\"]")
	}
	return fields
}

func stepName(step hcl.Traverser) string {
	switch step := step.(type) {
	case hcl.TraverseAttr:
		return step.Name
	case hcl.TraverseIndex:
		if text, err := convert.Convert(step.Key, cty.String); err == nil && text.IsKnown() && !text.IsNull() {
			return text.AsString()
		}
	}
	return ""
}

// possibleRuns has the shape of runs in the current rule. Nothing in it is known yet, but a wrong name is found.
func (p *project) possibleRuns() cty.Value {
	runs := map[string]cty.Value{}
	for name, rule := range p.rules {
		if name == p.current || rule.trigger != p.rules[p.current].trigger {
			continue
		}
		result := cty.DynamicVal
		if len(rule.fields) > 0 {
			result = cty.ObjectVal(lo.SliceToMap(rule.fields, func(field string) (string, cty.Value) { return field, cty.DynamicVal }))
		}
		unknown := outcomeValue(cty.UnknownVal(cty.Bool), cty.UnknownVal(cty.Bool), result)
		runs[name] = unknown
		if rule.entries[0].key != "" {
			runs[name] = cty.ObjectVal(lo.SliceToMap(rule.entries, func(entry entry) (string, cty.Value) { return entry.key, unknown }))
		}
	}
	return cty.ObjectVal(runs)
}

func outcomeValue(ok, ended, result cty.Value) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{"ok": ok, "ended": ended, "result": result})
}

// runsValue makes the outcomes of the other rules usable in expressions. A result that does not exist yet is unknown,
// so a condition about it is false and not a mistake.
func runsValue(outcomes model.Outcomes) (cty.Value, error) {
	var problem error
	convertOne := func(outcome model.Outcome, name string) cty.Value {
		result := cty.DynamicVal
		if outcome.Result != nil {
			resultType, err := ctyjson.ImpliedType(outcome.Result)
			if err == nil {
				result, err = ctyjson.Unmarshal(outcome.Result, resultType)
			}
			if err != nil {
				problem = fmt.Errorf("read the result of %s: %w", name, err)
			}
		}
		return outcomeValue(cty.BoolVal(outcome.OK), cty.BoolVal(outcome.Ended), result)
	}
	single, groups := outcomes.Nested()
	runs := lo.MapValues(single, convertOne)
	for name, entries := range groups {
		runs[name] = cty.ObjectVal(lo.MapValues(entries, convertOne))
	}
	if problem != nil {
		return cty.NilVal, problem
	}
	return cty.ObjectVal(runs), nil
}

// runsText says for people what a part of runs is now: a value when there is one, or else how far the rule is.
func (c *condition) runsText(traversal hcl.Traversal, variables map[string]cty.Value) string {
	const name, field = 2, 3 // the length of runs.name and runs.name.field
	context := &hcl.EvalContext{Variables: variables}
	if len(traversal) < name {
		return ""
	}
	if len(traversal) >= field {
		value, diags := traversal.TraverseAbs(context)
		if !diags.HasErrors() && value.IsWhollyKnown() {
			if encoded, err := ctyjson.Marshal(value, value.Type()); err == nil {
				return oneLine(traversal.SourceRange(), c.file) + " = " + c.shown(readable(encoded))
			}
		}
	}
	outcome, diags := traversal[:name].TraverseAbs(context)
	if diags.HasErrors() {
		return ""
	}
	label := "runs." + stepName(traversal[1])
	if text := progress(outcome); text != "" {
		if len(traversal) >= field && outcome.GetAttr("ok").True() {
			text += " without a result"
		}
		return label + " " + text
	}
	var parts []string
	for key, entry := range outcome.Elements() {
		parts = append(parts, key.AsString()+" "+progress(entry))
	}
	return label + ": " + strings.Join(parts, ", ")
}

// progress is empty for the entries of a for_each.
func progress(outcome cty.Value) string {
	if outcome.LengthInt() == 0 || !outcome.Type().HasAttribute("ended") || outcome.GetAttr("ended").Type() != cty.Bool {
		return ""
	}
	switch {
	case outcome.GetAttr("ok").True():
		return "is finished"
	case outcome.GetAttr("ended").True():
		return "gave up"
	default:
		return "is not finished"
	}
}
