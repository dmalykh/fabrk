package hcl

import (
	"maps"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/samber/lo"
)

// oldTrigger is what a trigger was called before.
const oldTrigger = "source"

// oldNames are attributes that are gone, and what to write instead.
var oldNames = map[string]string{
	oldTrigger:       "it is now called trigger: trigger = trigger.name",
	"on_stuck":       "a rule with ask = channel.name now asks there when it gives up",
	"attention":      "write a rule with question = \"...\" and when = the same condition",
	"attention_text": "write a rule with question = the same text",
	"question_label": "write a channel block and set ask = channel.name in the rule",
	"questions":      "write a channel block and set ask = channel.name in the rule",
	"owner":          "it belongs in a channel block with driver = \"github\"",
}

// withOld lets the old names of the top level through, so that explainOld can say more than "unsupported".
func withOld(schema *hcl.BodySchema) *hcl.BodySchema {
	return &hcl.BodySchema{
		Attributes: append(slices.Clone(schema.Attributes), hcl.AttributeSchema{Name: "on_stuck"}),
		Blocks:     append(slices.Clone(schema.Blocks), hcl.BlockHeaderSchema{Type: oldTrigger, LabelNames: []string{"name"}}),
	}
}

// explainOld reports the attributes that are gone, and takes them out.
func (p *project) explainOld(attrs hcl.Attributes) {
	for _, name := range slices.Sorted(maps.Keys(attrs)) {
		if instead, old := oldNames[name]; old {
			p.fail(attrs[name].NameRange, "%s does not exist any more: %s", name, instead)
			delete(attrs, name)
		}
	}
}

// noCommand are the attributes of a rule that make no sense without a command.
var noCommand = []string{"identity", "workdir", "timeout", "retries", "max_runs", "max_parallel", "done_when", "stop", "interactive", "on_uncertain", "max_usage_per_day", "once", "max_runs_key", "result"}

// ruleAttributes reads a rule, and checks what it must have: a command, or a question.
func (p *project) ruleAttributes(block *hcl.Block) hcl.Attributes {
	content, rest, diags := block.Body.PartialContent(ruleSchema)
	p.report(diags)
	attrs := content.Attributes
	others, diags := rest.JustAttributes()
	p.report(diags)
	needed := []string{"trigger", "identity", "workdir", "run"}
	if others[oldTrigger] != nil {
		needed = needed[1:]
	}
	p.explainOld(others)
	for _, name := range slices.Sorted(maps.Keys(others)) {
		p.fail(others[name].NameRange, "a rule has no attribute %q", name)
	}
	if attrs["question"] != nil {
		p.refuseSecrets(attrs["question"]) // it leaves this computer
		needed = lo.Intersect(needed, []string{"trigger"})
		if attrs["run"] != nil {
			p.fail(attrs["run"].NameRange, "a rule has run or question, not both")
		}
		for _, name := range noCommand {
			if attrs[name] != nil {
				p.fail(attrs[name].NameRange, "a rule with question runs no command, so it has no %s", name)
			}
		}
	}
	for _, name := range needed {
		if attrs[name] == nil {
			p.fail(block.DefRange, "the attribute %q is missing", name)
		}
	}
	return attrs
}
