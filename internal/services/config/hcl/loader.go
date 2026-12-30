// Package hcl reads the configuration from HCL files.
package hcl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/samber/lo"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/gocty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	defaultMaxParallel     = 3
	defaultRuleMaxParallel = 1
	defaultRetries         = 3
	defaultTimeout         = time.Hour
	defaultCloseAfter      = 3 * time.Minute
	defaultChannelEvery    = time.Minute
)

var (
	_ core.ConfigLoader = (*Loader)(nil)

	defaultRetryPauses = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

	namePattern    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	ghPattern      = regexp.MustCompile(`(^|[\s|;&(])gh\s`)
	ghScopePattern = regexp.MustCompile(`\b(org|repo|user):|\s(--repo|--owner)[\s=]|\s-R|\b(repos|orgs)/`)

	rootSchema = &hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{{Name: "max_parallel"}, {Name: "retry_pauses"}, {Name: "close_after"}, {Name: "max_usage_per_day"}},
		Blocks: []hcl.BlockHeaderSchema{
			{Type: "variable", LabelNames: []string{"name"}},
			{Type: "identity", LabelNames: []string{"name"}},
			{Type: "trigger", LabelNames: []string{"name"}},
			{Type: "channel", LabelNames: []string{"name"}},
			{Type: "rule", LabelNames: []string{"name"}},
		},
	}
	identitySchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "env"}}}
	triggerSchema  = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{
		{Name: "id"}, {Name: "name"}, {Name: "type"}, {Name: "parent"}, {Name: "filter"}, {Name: "identity", Required: true}, {Name: "every", Required: true}, {Name: "command"}, {Name: "driver"},
	}}
	channelSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{
		{Name: "identity", Required: true}, {Name: "driver"}, {Name: "send"}, {Name: "receive"}, {Name: "every"}, {Name: "remind_after"},
	}}
	ruleSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{
		{Name: "trigger"}, {Name: "identity"}, {Name: "workdir"}, {Name: "run"}, {Name: "question"},
		{Name: "when"}, {Name: "key"}, {Name: "settle"}, {Name: "timeout"}, {Name: "retries"}, {Name: "max_runs"}, {Name: "max_parallel"},
		{Name: "done_when"}, {Name: "stop"}, {Name: "interactive"}, {Name: "for_each"}, {Name: "ask"}, {Name: "on_uncertain"}, {Name: "max_usage_per_day"},
		{Name: "once"}, {Name: "max_runs_key"}, {Name: "result"},
	}}
)

// Config has the settings of the Loader.
type Config struct {
	Environ []string // for FABRK_VAR_<name> and HOME
}

// Loader reads all *.hcl files and secret.vars of a directory.
type Loader struct {
	logger   *slog.Logger
	drivers  map[string]core.Driver
	channels map[string]core.ChannelDriver
	cfg      Config
}

func New(logger *slog.Logger, drivers map[string]core.Driver, channels map[string]core.ChannelDriver, cfg Config) *Loader {
	return &Loader{logger: logger.With("service", "config"), drivers: drivers, channels: channels, cfg: cfg}
}

// Load reports all mistakes at once, each with file and line. With a mistake the result has only the secrets that could be read.
func (l *Loader) Load(ctx context.Context, dir string) (model.Config, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.hcl"))
	if err != nil {
		return model.Config{}, fmt.Errorf("find .hcl files: %w", err)
	}
	if len(paths) == 0 {
		return model.Config{}, core.ErrNoProject
	}
	slices.Sort(paths)

	project := &project{dir: dir, environ: l.cfg.Environ, drivers: l.drivers, channels: l.channels, texts: map[string][]byte{}}
	files := make([]*hcl.File, 0, len(paths))
	parser := hclparse.NewParser()
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			project.report(hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "read the configuration: " + err.Error()}})
			continue
		}
		file, diags := parser.ParseHCL(text, filepath.Base(path))
		project.report(diags)
		files = append(files, file)
	}
	body := hcl.MergeFiles(files)
	if err := project.err(); err != nil {
		project.broken = true
		_, blocks, _ := project.blocks(body)
		project.variables = project.decodeVariables(ctx, blocks["variable"])
		return model.Config{Secrets: project.possibleSecrets()}, err
	}

	cfg := project.decode(ctx, body, parser.Sources())
	if err := project.err(); err != nil {
		return model.Config{Secrets: project.possibleSecrets()}, err
	}
	l.logger.DebugContext(ctx, "configuration loaded", "dir", dir, "triggers", len(cfg.Triggers), "rules", len(cfg.Rules))
	return cfg, nil
}

// project collects the mistakes while one directory is read.
type project struct {
	dir        string
	environ    []string
	drivers    map[string]core.Driver
	channels   map[string]core.ChannelDriver
	texts      map[string][]byte // by file name
	diags      hcl.Diagnostics
	variables  map[string]variable
	identities map[string]model.Identity
	private    map[string]string // all of secret.vars
	rules      map[string]ruleOutline
	current    string    // the name of the block of the rule that is read now
	each       cty.Value // its entry of for_each, or nothing
	broken     bool      // the syntax is wrong, so parts of the configuration can be missing
}

func (p *project) report(diags hcl.Diagnostics) { p.diags = append(p.diags, diags...) }

func (p *project) fail(where hcl.Range, format string, args ...any) {
	p.report(hcl.Diagnostics{{Severity: hcl.DiagError, Summary: fmt.Sprintf(format, args...), Subject: &where}})
}

// err never quotes the file, because it may contain a secret.
func (p *project) err() error {
	var problems []error
	for _, diag := range p.diags {
		if diag.Severity == hcl.DiagError {
			problems = append(problems, errors.New(describe(diag)))
		}
	}
	return errors.Join(lo.UniqBy(problems, error.Error)...) // the entries of a for_each have the same mistakes
}

func describe(diag *hcl.Diagnostic) string {
	text := strings.TrimSuffix(diag.Summary, ".")
	if diag.Detail != "" {
		text += ": " + strings.Join(strings.Fields(diag.Detail), " ")
	}
	if diag.Subject == nil {
		return text
	}
	return fmt.Sprintf("%s:%d: %s", diag.Subject.Filename, diag.Subject.Start.Line, text)
}

// blocks returns the blocks by type, and the names of all as type.name.
func (p *project) blocks(body hcl.Body) (content *hcl.BodyContent, blocks map[string]hcl.Blocks, names map[string]bool) {
	content, diags := body.Content(withOld(rootSchema))
	p.report(diags)
	p.explainOld(content.Attributes)

	blocks, names = map[string]hcl.Blocks{}, map[string]bool{}
	for _, block := range content.Blocks {
		if block.Type == oldTrigger {
			p.fail(block.TypeRange, "%s is now called trigger, also in rules: trigger = trigger.%s", oldTrigger, block.Labels[0])
			block.Type = "trigger" // so that its other mistakes are found too
		}
		name := block.Labels[0]
		if !namePattern.MatchString(name) {
			p.fail(block.LabelRanges[0], "the name %q may contain only letters, digits, _ and -", name)
		}
		if names[block.Type+"."+name] {
			p.fail(block.LabelRanges[0], "duplicate %s %q", block.Type, name)
		}
		names[block.Type+"."+name] = true
		blocks[block.Type] = append(blocks[block.Type], block)
	}
	return content, blocks, names
}

func (p *project) decode(ctx context.Context, body hcl.Body, texts map[string][]byte) model.Config {
	p.texts = texts
	content, blocks, names := p.blocks(body)
	p.variables = p.decodeVariables(ctx, blocks["variable"])
	p.identities = map[string]model.Identity{}
	for _, block := range blocks["identity"] {
		p.identities[block.Labels[0]] = p.decodeIdentity(block)
	}

	cfg := model.Config{
		Dir:         p.dir,
		MaxParallel: p.number(content.Attributes["max_parallel"], defaultMaxParallel, 1),
		RetryPauses: p.durations(content.Attributes["retry_pauses"], defaultRetryPauses, 0),
		MaxUsage:    p.usage(content.Attributes["max_usage_per_day"]),
		CloseAfter:  p.duration(content.Attributes["close_after"], defaultCloseAfter, 0),
		Secrets:     p.secrets(),
	}
	for _, block := range blocks["trigger"] {
		cfg.Triggers = append(cfg.Triggers, p.decodeTrigger(block))
	}
	for _, block := range blocks["channel"] {
		cfg.Channels = append(cfg.Channels, p.decodeChannel(block))
	}
	p.rules = p.outlines(blocks["rule"])
	for _, block := range blocks["rule"] {
		cfg.Rules = append(cfg.Rules, p.decodeEntries(block, names)...)
	}
	return cfg
}

func (p *project) decodeIdentity(block *hcl.Block) model.Identity {
	content, diags := block.Body.Content(identitySchema)
	p.report(diags)
	identity := model.Identity{Name: block.Labels[0], Env: map[string]string{}}
	attr := content.Attributes["env"]
	if attr == nil {
		return identity
	}
	value, ok := p.constant(attr)
	if !ok {
		return identity
	}
	texts, err := convert.Convert(value, cty.Map(cty.String))
	if err != nil || texts.IsNull() {
		p.fail(attr.Range, "env must be a map of texts")
		return identity
	}
	for name, text := range texts.AsValueMap() {
		if text.IsNull() {
			p.fail(attr.Range, "env: %s has no value", name)
			continue
		}
		identity.Env[name] = text.AsString()
	}
	return identity
}

func (p *project) decodeTrigger(block *hcl.Block) model.Trigger {
	content, rest, diags := block.Body.PartialContent(triggerSchema)
	p.report(diags)
	attrs := content.Attributes
	others, diags := rest.JustAttributes()
	p.report(diags)
	p.explainOld(others)
	trigger := model.Trigger{
		Name:     block.Labels[0],
		Dir:      p.dir,
		Identity: p.identity(attrs["identity"]),
		ID:       p.template(attrs["id"], usage{item: true}),
		ItemName: p.template(attrs["name"], usage{item: true}),
		ItemType: p.template(attrs["type"], usage{item: true}),
		Parent:   p.template(attrs["parent"], usage{item: true}),
		Filter:   p.condition(attrs["filter"], usage{item: true}),
		Every:    p.duration(attrs["every"], 0, time.Nanosecond),
		Text:     p.settings(attrs, others),
	}
	if attrs["driver"] != nil {
		p.decodeDriver(block, &trigger, attrs, others)
		return trigger
	}
	for _, name := range slices.Sorted(maps.Keys(others)) {
		p.fail(others[name].NameRange, "a trigger with a command has no attribute %q", name)
	}
	for _, name := range []string{"id", "command"} {
		if attrs[name] == nil {
			p.fail(block.DefRange, "the attribute %q is missing", name)
		}
	}
	if attr := attrs["command"]; attr != nil {
		trigger.Command = p.command(attr)
		if ghPattern.MatchString(trigger.Command) && !ghScopePattern.MatchString(trigger.Command) {
			p.fail(attr.Range, "command calls gh without org:, repo: or user:, so it would search all of GitHub")
		}
	}
	return trigger
}

// decodeDriver gives all attributes that fabrk does not know to the driver.
func (p *project) decodeDriver(block *hcl.Block, trigger *model.Trigger, attrs, others hcl.Attributes) {
	if attrs["command"] != nil {
		p.fail(attrs["command"].NameRange, "a trigger has a command or a driver, not both")
	}
	trigger.Driver, trigger.Settings = readDriver(p, block, attrs["driver"], others, p.drivers)
}

// readDriver returns the name of the driver, and all attributes that fabrk does not know as its settings.
func readDriver[T interface {
	Check(settings json.RawMessage) error
}](p *project, block *hcl.Block, attr *hcl.Attribute, others hcl.Attributes, drivers map[string]T) (name string, text json.RawMessage) {
	value, ok := p.constant(attr)
	if !ok {
		return "", nil
	}
	name = p.text(attr, value)
	driver, known := drivers[name]
	if !known {
		p.fail(attr.Range, "the driver %q does not exist, there is: %s", name, strings.Join(slices.Sorted(maps.Keys(drivers)), ", "))
		return name, nil
	}
	settings := map[string]cty.Value{}
	for key, attr := range others {
		p.refuseSecrets(attr)
		setting, ok := p.constant(attr)
		if !ok {
			return name, nil
		}
		settings[key] = setting
	}
	object := cty.ObjectVal(settings)
	text, err := ctyjson.Marshal(object, object.Type())
	if err == nil {
		err = driver.Check(text)
	}
	if err != nil {
		p.fail(block.DefRange, "%s %s: %s", block.Type, block.Labels[0], err)
	}
	return name, text
}

func (p *project) decodeChannel(block *hcl.Block) model.Channel {
	content, rest, diags := block.Body.PartialContent(channelSchema)
	p.report(diags)
	attrs := content.Attributes
	others, diags := rest.JustAttributes()
	p.report(diags)
	channel := model.Channel{
		Name:     block.Labels[0],
		Dir:      p.dir,
		Identity: p.identity(attrs["identity"]),
		Every:    p.duration(attrs["every"], defaultChannelEvery, time.Nanosecond),

		RemindAfter: p.durations(attrs["remind_after"], nil, time.Nanosecond),
	}
	if attrs["driver"] != nil {
		for _, name := range []string{"send", "receive"} {
			if attrs[name] != nil {
				p.fail(attrs[name].NameRange, "a channel has commands or a driver, not both")
			}
		}
		channel.Driver, channel.Settings = readDriver(p, block, attrs["driver"], others, p.channels)
		return channel
	}
	for _, name := range slices.Sorted(maps.Keys(others)) {
		p.fail(others[name].NameRange, "a channel with commands has no attribute %q", name)
	}
	if attrs["send"] == nil {
		p.fail(block.DefRange, "a channel needs send or driver")
	}
	channel.Send, channel.Receive = p.command(attrs["send"]), p.command(attrs["receive"])
	return channel
}

// command is a text that depends on no item.
func (p *project) command(attr *hcl.Attribute) string {
	if attr == nil {
		return ""
	}
	p.refuseSecrets(attr)
	value, ok := p.constant(attr)
	if !ok {
		return ""
	}
	return p.text(attr, value)
}

func (p *project) decodeRule(block *hcl.Block, names map[string]bool) model.Rule {
	attrs := p.ruleAttributes(block)
	condition := usage{item: true, runs: true, each: true}
	command := usage{item: true, run: true, runs: true, each: true, command: true}
	path := command
	path.path = true
	rule := model.Rule{
		Name:         block.Labels[0],
		Trigger:      p.reference(attrs["trigger"], "trigger"),
		Identity:     p.identity(attrs["identity"]),
		Run:          p.template(attrs["run"], command),
		Workdir:      p.template(attrs["workdir"], path),
		Stop:         p.template(attrs["stop"], command),
		Question:     p.template(attrs["question"], usage{item: true, runs: true, each: true}),
		When:         p.condition(attrs["when"], condition),
		DoneWhen:     p.condition(attrs["done_when"], condition),
		WhenText:     p.writtenText(attrs["when"]),
		DoneWhenText: p.writtenText(attrs["done_when"]),
		Key:          p.template(attrs["key"], usage{item: true, each: true}),
		Settle:       p.duration(attrs["settle"], 0, 0),
		Retries:      p.number(attrs["retries"], defaultRetries, 0),
		MaxRuns:      p.number(attrs["max_runs"], 0, 1),
		MaxRunsKey:   p.template(attrs["max_runs_key"], usage{item: true, each: true}),
		Once:         p.flag(attrs["once"]),
		MaxParallel:  p.number(attrs["max_parallel"], defaultRuleMaxParallel, 1),
		MaxUsage:     p.usage(attrs["max_usage_per_day"]),
		Interactive:  p.flag(attrs["interactive"]),
		Ask:          p.reference(attrs["ask"], "channel"),
		Fields:       p.rules[block.Labels[0]].fields,
		Uncertain:    p.uncertain(attrs["on_uncertain"]),
		Text: model.RuleText{
			When: p.partTexts(attrs["when"]), DoneWhen: p.partTexts(attrs["done_when"]), Key: p.writtenText(attrs["key"]), MaxRunsKey: p.writtenText(attrs["max_runs_key"]), Workdir: p.writtenText(attrs["workdir"]),
			Run: p.longText(attrs["run"]), Stop: p.longText(attrs["stop"]), Question: p.longText(attrs["question"]),
		},
	}
	rule.Timeout = p.duration(attrs["timeout"], lo.Ternary(rule.Interactive, 0, defaultTimeout), time.Nanosecond)
	if attrs["max_runs_key"] != nil && attrs["max_runs"] == nil {
		p.fail(attrs["max_runs_key"].NameRange, "max_runs_key needs max_runs")
	}
	if rule.Trigger != "" && !names["trigger."+rule.Trigger] {
		p.fail(attrs["trigger"].Expr.Range(), "trigger.%s is not defined", rule.Trigger)
	}
	if rule.Ask != "" && !names["channel."+rule.Ask] {
		p.fail(attrs["ask"].Expr.Range(), "channel.%s is not defined", rule.Ask)
	}
	return rule
}

func (p *project) uncertain(attr *hcl.Attribute) model.OnUncertain {
	if attr == nil {
		return model.UncertainRetry
	}
	value, ok := p.constant(attr)
	if !ok {
		return model.UncertainRetry
	}
	chosen := model.OnUncertain(p.text(attr, value))
	if chosen != model.UncertainRetry && chosen != model.UncertainStuck {
		p.fail(attr.Range, "on_uncertain must be %q or %q", model.UncertainRetry, model.UncertainStuck)
	}
	return chosen
}

// reference reads kind.name without evaluating it.
func (p *project) reference(attr *hcl.Attribute, kind string) string {
	if attr == nil {
		return ""
	}
	traversal, diags := hcl.AbsTraversalForExpr(attr.Expr)
	if !diags.HasErrors() && len(traversal) == 2 && traversal.RootName() == kind {
		if name, ok := traversal[1].(hcl.TraverseAttr); ok {
			return name.Name
		}
	}
	p.fail(attr.Expr.Range(), "%s must be a reference like %s.name, without quotes", attr.Name, kind)
	return ""
}

func (p *project) identity(attr *hcl.Attribute) model.Identity {
	name := p.reference(attr, "identity")
	if name == "" {
		return model.Identity{}
	}
	identity, ok := p.identities[name]
	if !ok {
		p.fail(attr.Expr.Range(), "identity.%s is not defined", name)
	}
	return identity
}

// constant evaluates an expression that may only use var.
func (p *project) constant(attr *hcl.Attribute) (cty.Value, bool) {
	if !p.checkNames(attr, usage{}) {
		return cty.NilVal, false
	}
	value, diags := attr.Expr.Value(&hcl.EvalContext{Variables: p.variableValues(), Functions: functions})
	p.report(diags)
	if diags.HasErrors() || !value.IsWhollyKnown() { // unknown: a variable without a value, already reported
		return cty.NilVal, false
	}
	if value.IsNull() {
		p.fail(attr.Range, "%s has no value", attr.Name)
		return cty.NilVal, false
	}
	return value, true
}

func (p *project) text(attr *hcl.Attribute, value cty.Value) string {
	text, err := convert.Convert(value, cty.String)
	if err != nil || text.IsNull() {
		p.fail(attr.Range, "%s must be a text", attr.Name)
		return ""
	}
	return text.AsString()
}

func (p *project) duration(attr *hcl.Attribute, fallback, least time.Duration) time.Duration {
	if attr == nil {
		return fallback
	}
	value, ok := p.constant(attr)
	if !ok {
		return fallback
	}
	return p.parseDuration(attr, p.text(attr, value), least)
}

func (p *project) parseDuration(attr *hcl.Attribute, text string, least time.Duration) time.Duration {
	duration, err := time.ParseDuration(text)
	switch {
	case err != nil:
		p.fail(attr.Range, "%s: %q is not a time like \"90s\", \"5m\" or \"1h\"", attr.Name, text)
	case duration < least:
		p.fail(attr.Range, "%s: %q is too short", attr.Name, text)
	}
	return duration
}

func (p *project) durations(attr *hcl.Attribute, fallback []time.Duration, least time.Duration) []time.Duration {
	if attr == nil {
		return fallback
	}
	value, ok := p.constant(attr)
	if !ok {
		return nil
	}
	texts, err := convert.Convert(value, cty.List(cty.String))
	if err != nil || texts.LengthInt() == 0 {
		p.fail(attr.Range, "%s must be a list with at least one time", attr.Name)
		return nil
	}
	return lo.Map(texts.AsValueSlice(), func(text cty.Value, _ int) time.Duration {
		if text.IsNull() {
			p.fail(attr.Range, "%s has an empty value", attr.Name)
			return 0
		}
		return p.parseDuration(attr, text.AsString(), least)
	})
}

func (p *project) number(attr *hcl.Attribute, fallback, least int) int {
	if attr == nil {
		return fallback
	}
	value, ok := p.constant(attr)
	if !ok {
		return fallback
	}
	number := 0
	if err := gocty.FromCtyValue(value, &number); err != nil || number < least {
		p.fail(attr.Range, "%s must be a whole number, at least %d", attr.Name, least)
	}
	return number
}

// usage is a limit in a unit that only the commands know.
func (p *project) usage(attr *hcl.Attribute) float64 {
	if attr == nil {
		return 0
	}
	value, ok := p.constant(attr)
	if !ok {
		return 0
	}
	limit := 0.0
	if err := gocty.FromCtyValue(value, &limit); err != nil || limit <= 0 {
		p.fail(attr.Range, "%s must be a number above 0", attr.Name)
	}
	return limit
}

func (p *project) flag(attr *hcl.Attribute) bool {
	if attr == nil {
		return false
	}
	value, ok := p.constant(attr)
	if !ok {
		return false
	}
	flag := false
	if err := gocty.FromCtyValue(value, &flag); err != nil {
		p.fail(attr.Range, "%s must be true or false", attr.Name)
	}
	return flag
}

func (p *project) writtenText(attr *hcl.Attribute) string {
	if attr == nil {
		return ""
	}
	return oneLine(attr.Expr.Range(), p.texts[attr.Expr.Range().Filename])
}

// partTexts are the parts of a condition between &&.
func (p *project) partTexts(attr *hcl.Attribute) []string {
	if attr == nil {
		return nil
	}
	return lo.Map(splitAnd(attr.Expr), func(expr hcl.Expression, _ int) string {
		return oneLine(expr.Range(), p.texts[expr.Range().Filename])
	})
}

// settings are all attributes of a block in the order of the file.
func (p *project) settings(known, others hcl.Attributes) []model.Setting {
	attrs := append(lo.Values(known), lo.Values(others)...)
	slices.SortFunc(attrs, func(a, b *hcl.Attribute) int { return a.Range.Start.Byte - b.Range.Start.Byte })
	return lo.Map(attrs, func(attr *hcl.Attribute, _ int) model.Setting {
		return model.Setting{Name: attr.Name, Text: p.longText(attr)}
	})
}

// longText keeps the lines of a command.
func (p *project) longText(attr *hcl.Attribute) string {
	if attr == nil {
		return ""
	}
	return strings.TrimSpace(string(attr.Expr.Range().SliceBytes(p.texts[attr.Expr.Range().Filename])))
}

func oneLine(where hcl.Range, file []byte) string {
	return strings.Join(strings.Fields(string(where.SliceBytes(file))), " ")
}
