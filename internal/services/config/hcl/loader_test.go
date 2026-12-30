package hcl

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const home = "/home/me"

var minimal = map[string]string{
	"rules.hcl": `
variable "writer_token" {
  sensitive = true
}
identity "writer" {
  env = { GH_TOKEN = var.writer_token }
}
trigger "prs" {
  id       = item.url
  identity = identity.writer
  every    = "2m"
  command  = "cat items.json"
}
rule "review" {
  trigger  = trigger.prs
  identity = identity.writer
  workdir  = "~/work"
  run      = "echo ${item.url}"
}
`,
	"secret.vars": `writer_token = "s3cret"`,
}

// shop is a driver that wants the setting "query".
type shop struct{ core.Driver }

func (shop) Check(settings json.RawMessage) error {
	if !strings.Contains(string(settings), `"query"`) {
		return errors.New("query is missing")
	}
	return nil
}

// post is a driver of a channel that wants the setting "to".
type post struct{ core.ChannelDriver }

func (post) Check(settings json.RawMessage) error {
	if !strings.Contains(string(settings), `"to"`) {
		return errors.New("to is missing")
	}
	return nil
}

func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for name, text := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	return dir
}

func load(t *testing.T, dir string, environ ...string) (model.Config, error) {
	t.Helper()
	loader := New(slog.New(slog.DiscardHandler), map[string]core.Driver{"shop": shop{}, "github": shop{}}, map[string]core.ChannelDriver{"post": post{}}, Config{Environ: append(environ, "HOME="+home)})
	return loader.Load(t.Context(), dir)
}

// change returns the minimal configuration with one text replaced in rules.hcl.
func change(t *testing.T, from, to string) map[string]string {
	t.Helper()
	files := maps.Clone(minimal)
	require.Contains(t, files["rules.hcl"], from)
	files["rules.hcl"] = strings.Replace(files["rules.hcl"], from, to, 1)
	return files
}

func TestLoadSpecExample(t *testing.T) {
	spec, err := os.ReadFile("../../../../docs/spec.md")
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(spec), "```hcl\n")
	require.True(t, found)
	example, _, _ := strings.Cut(rest, "```")
	dir := writeProject(t, map[string]string{
		"fabrk.hcl":   example,
		"secret.vars": "writer_token = \"w1\"\nreviewer_token = \"r1\"\n",
	})

	cfg, err := load(t, dir)
	require.NoError(t, err)

	assert.Equal(t, dir, cfg.Dir)
	assert.Equal(t, 3, cfg.MaxParallel)
	assert.Equal(t, []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}, cfg.RetryPauses)
	assert.Equal(t, 3*time.Minute, cfg.CloseAfter)
	assert.ElementsMatch(t, []string{"w1", "r1"}, cfg.Secrets)

	require.Len(t, cfg.Triggers, 2)
	assert.Equal(t, "issues", cfg.Triggers[0].Name)
	assert.Equal(t, 5*time.Minute, cfg.Triggers[0].Every)
	assert.Equal(t, dir, cfg.Triggers[0].Dir)
	assert.Equal(t, "github", cfg.Triggers[0].Driver)
	assert.JSONEq(t, `{"query":"org:my-org is:issue is:open"}`, string(cfg.Triggers[0].Settings))

	names := lo.Map(cfg.Rules, func(rule model.Rule, _ int) string { return rule.Name })
	require.Equal(t, []string{"implement", "review", "answer-review", "fix-ci", "close-issue"}, names)
	implement, review, answer := cfg.Rules[0], cfg.Rules[1], cfg.Rules[2]

	assert.True(t, implement.Interactive)
	assert.Zero(t, implement.Timeout)
	assert.NotNil(t, implement.DoneWhen)
	assert.Equal(t, `item.pr == "open" || item.pr == "merged"`, implement.DoneWhenText)
	assert.NotNil(t, implement.Stop)
	assert.Nil(t, implement.Key)

	assert.Equal(t, "prs", review.Trigger)
	assert.Equal(t, 6, review.MaxRuns)
	assert.Equal(t, 2*time.Minute, review.Settle)
	assert.Equal(t, time.Hour, review.Timeout)
	assert.Equal(t, 3, review.Retries)
	assert.Equal(t, 1, review.MaxParallel)
	assert.Equal(t, "item.needs_review", review.WhenText)
	assert.Nil(t, review.DoneWhen)
	assert.Nil(t, review.Stop)

	assert.Equal(t, model.Identity{Name: "writer", Env: map[string]string{"GH_TOKEN": "w1"}}, answer.Identity)
	assert.Equal(t, "r1", review.Identity.Env["GH_TOKEN"])
}

func TestLoadErrors(t *testing.T) {
	const run = `run      = "echo ${item.url}"`
	secretIn := func(name string) string { return run + "\n" + name + ` = "x ${var.writer_token}"` }

	tests := map[string]struct {
		from, to string
		want     []string
	}{
		"unknown identity":        {"identity = identity.writer\n  workdir", "identity = identity.writr\n  workdir", []string{"identity.writr", "rules.hcl:16"}},
		"unknown trigger":         {"= trigger.prs", "= trigger.pr", []string{"trigger.pr", "rules.hcl:"}},
		"quoted reference":        {"= trigger.prs", `= "prs"`, []string{"trigger", "rules.hcl:"}},
		"rule without workdir":    {`workdir  = "~/work"`, "", []string{"workdir"}},
		"rule without trigger":    {"trigger  = trigger.prs", "", []string{`"trigger"`}},
		"rule without identity":   {"identity = identity.writer\n  workdir", "workdir", []string{`"identity"`}},
		"rule without run":        {run, "", []string{`"run"`}},
		"trigger without id":      {"id       = item.url", "", []string{`"id"`}},
		"trigger without every":   {`every    = "2m"`, "", []string{`"every"`}},
		"trigger without command": {`command  = "cat items.json"`, "", []string{`"command"`}},
		"setting of a command":    {`command  = "cat items.json"`, "command = \"x\"\nquery = \"a\"", []string{`"query"`, "rules.hcl:"}},
		"unknown driver":          {`command  = "cat items.json"`, `driver = "shp"`, []string{`"shp"`, "there is: github, shop", "rules.hcl:"}},
		"driver and command":      {`command  = "cat items.json"`, "driver = \"shop\"\nquery = \"a\"\ncommand = \"x\"", []string{"not both"}},
		"mistake in a setting":    {`command  = "cat items.json"`, `driver = "shop"`, []string{"trigger prs: query is missing", "rules.hcl:"}},
		"secret in a setting":     {`command  = "cat items.json"`, "driver = \"shop\"\nquery = var.writer_token", []string{"sensitive"}},
		"every is no duration":    {`"2m"`, `"3 minutes"`, []string{"every", "3 minutes"}},
		"every is zero":           {`"2m"`, `"0s"`, []string{"every"}},
		"no retry pauses":         {`trigger "prs"`, "retry_pauses = []\ntrigger \"prs\"", []string{"retry_pauses"}},
		"negative close_after":    {`trigger "prs"`, "close_after = \"-1s\"\ntrigger \"prs\"", []string{"close_after"}},
		"max_parallel is zero":    {run, run + "\nmax_parallel = 0", []string{"max_parallel"}},
		"on_uncertain":            {run, run + "\non_uncertain = \"stop\"", []string{`on_uncertain must be "retry" or "stuck"`, "rules.hcl:"}},
		"no usage":                {run, run + "\nmax_usage_per_day = 0", []string{"max_usage_per_day must be a number above 0"}},
		"key without a limit":     {run, run + "\nmax_runs_key = item.x", []string{"max_runs_key needs max_runs"}},
		"once with a question":    {run, `question = "x"` + "\nonce = true", []string{"so it has no once"}},
		"question and run":        {run, run + "\nquestion = \"x\"", []string{"run or question, not both", "a rule with question runs no command, so it has no workdir"}},
		"secret in a question":    {run, secretIn("question"), []string{"sensitive"}},
		"filter is a text":        {`every    = "2m"`, "every = \"2m\"\nfilter = \"x\"", []string{"filter"}},
		"old block":               {`trigger "prs"`, `source "prs"`, []string{"source is now called trigger, also in rules: trigger = trigger.prs"}},
		"old reference":           {"trigger  = trigger.prs", "source = source.prs", []string{"source does not exist any more: it is now called trigger", "rules.hcl:"}},
		"old on_stuck":            {`trigger "prs"`, "on_stuck = \"x\"\ntrigger \"prs\"", []string{"on_stuck does not exist any more", "ask = channel.name"}},
		"old attention":           {`every    = "2m"`, "every = \"2m\"\nattention = true\nattention_text = \"x\"", []string{"attention does not exist any more", "attention_text does not", "question = "}},
		"old question_label":      {`every    = "2m"`, "every = \"2m\"\nquestion_label = \"x\"", []string{"question_label does not exist any more: write a channel block"}},
		"unknown attribute":       {run, run + "\nwen = true", []string{"wen"}},
		"unknown block":           {`trigger "prs"`, "sauce \"x\" {}\ntrigger \"prs\"", []string{"sauce"}},
		"unknown variable":        {run, `run = "echo ${var.nope}"`, []string{"var.nope", "rules.hcl:"}},
		"unknown function":        {run, run + "\nwhen = nope(item.url)", []string{"nope", "rules.hcl:"}},
		"item in a trigger":       {`"cat items.json"`, `"cat ${item.url}"`, []string{"item", "rules.hcl:"}},
		"when is a text":          {run, run + "\nwhen = \"ready\"", []string{"when"}},
		"bad rule name":           {`rule "review"`, `rule "re view"`, []string{"re view"}},
		"duplicate rule":          {`rule "review"`, "rule \"review\" {\n trigger = trigger.prs\n identity = identity.writer\n workdir = \"/\"\n run = \"x\"\n}\nrule \"review\"", []string{"duplicate", "review"}},
		"secret in run":           {run, `run = "x ${var.writer_token}"`, []string{"sensitive", "writer_token"}},
		"secret in stop":          {run, secretIn("stop"), []string{"sensitive"}},
		"secret in workdir":       {`"~/work"`, `"~/${var.writer_token}"`, []string{"sensitive"}},
		"secret in a function":    {run, `run = join("", values(var))`, []string{"var"}},
		"secret in a command":     {`"cat items.json"`, `"cat ${var.writer_token}"`, []string{"sensitive"}},
		"gh without a scope":      {"cat items.json", "gh search prs is:open", []string{"org:, repo: or user:"}},
		"gh in a pipe":            {"cat items.json", "cat x |gh api graphql", []string{"org:, repo: or user:"}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, writeProject(t, change(t, test.from, test.to)))
			require.Error(t, err)
			for _, want := range test.want {
				assert.ErrorContains(t, err, want)
			}
			assert.NotContains(t, err.Error(), "s3cret")
		})
	}
}

func TestLoadDriver(t *testing.T) {
	const command, id = `command  = "cat items.json"`, "id       = item.url"
	files := change(t, command, "driver = \"shop\"\nquery = \"a ${lower(\"B\")}\"\nlimit = 6\nreviewers = [\"x\"]")
	files["rules.hcl"] = strings.Replace(files["rules.hcl"], id, "", 1)
	cfg, err := load(t, writeProject(t, files))
	require.NoError(t, err)
	assert.Equal(t, "shop", cfg.Triggers[0].Driver)
	assert.Empty(t, cfg.Triggers[0].Command)
	assert.Nil(t, cfg.Triggers[0].ID)
	assert.JSONEq(t, `{"query":"a b","limit":6,"reviewers":["x"]}`, string(cfg.Triggers[0].Settings))
}

func TestVariableCommand(t *testing.T) {
	withCommand := func(command string) string {
		files := change(t, "sensitive = true", "sensitive = true\n  command = \""+command+"\"")
		delete(files, "secret.vars")
		return writeProject(t, files)
	}
	path := "PATH=/usr/bin:/bin"

	cfg, err := load(t, withCommand("echo t0ken-$FABRK_VAR_other"), path, "FABRK_VAR_other=x")
	require.NoError(t, err)
	assert.Equal(t, "t0ken-", cfg.Rules[0].Identity.Env["GH_TOKEN"], "the command does not see other variables")
	assert.Equal(t, []string{"t0ken-"}, cfg.Secrets)

	cfg, err = load(t, withCommand("exit 1"), path, "FABRK_VAR_writer_token=mine")
	require.NoError(t, err, "a value from outside comes first")
	assert.Equal(t, "mine", cfg.Rules[0].Identity.Env["GH_TOKEN"])

	_, err = load(t, withCommand("echo s3cret; echo s3cret >&2; exit 3"), path)
	require.ErrorContains(t, err, "exit status 3")
	require.ErrorContains(t, err, "rules.hcl:")
	assert.NotContains(t, err.Error(), "s3cret")

	_, err = load(t, withCommand("true"), path)
	assert.ErrorContains(t, err, "printed nothing")
}

func TestLoadVariableErrors(t *testing.T) {
	t.Run("no value", func(t *testing.T) {
		files := maps.Clone(minimal)
		delete(files, "secret.vars")
		_, err := load(t, writeProject(t, files))
		assert.ErrorContains(t, err, "FABRK_VAR_writer_token")
	})
	t.Run("undeclared name", func(t *testing.T) {
		files := maps.Clone(minimal)
		files["secret.vars"] += "\nother = \"x\"\n"
		_, err := load(t, writeProject(t, files))
		assert.ErrorContains(t, err, "other")
	})
	t.Run("readable by others", func(t *testing.T) {
		dir := writeProject(t, minimal)
		require.NoError(t, os.Chmod(filepath.Join(dir, "secret.vars"), 0o644))
		_, err := load(t, dir)
		assert.ErrorContains(t, err, "secret.vars")
		assert.ErrorContains(t, err, "0600")
	})
	t.Run("broken secret.vars does not print the secret", func(t *testing.T) {
		files := maps.Clone(minimal)
		files["secret.vars"] = "writer_token = s3cret"
		_, err := load(t, writeProject(t, files))
		require.ErrorContains(t, err, "secret.vars")
		assert.NotContains(t, err.Error(), "s3cret")
	})
	t.Run("no hcl files", func(t *testing.T) {
		_, err := load(t, writeProject(t, map[string]string{"a.txt": ""}))
		assert.ErrorContains(t, err, "no .hcl files")
	})
}

func TestLoadReportsAllErrors(t *testing.T) {
	files := change(t, "identity.writer\n  workdir", "identity.writr\n  workdir")
	files["more.hcl"] = `rule "x" { wen = true }`
	_, err := load(t, writeProject(t, files))
	assert.ErrorContains(t, err, "identity.writr")
	assert.ErrorContains(t, err, "wen")
}

func TestGhScopeAccepted(t *testing.T) {
	for _, command := range []string{
		"gh search prs org:a", "gh search prs repo:a/b", "gh search prs user:a", "gh pr list --repo a/b", "gh pr list -R a/b",
		"gh search issues --owner a", "gh api repos/a/b/pulls", "gh api orgs/a/x", "./github-items.sh", "cat high.json",
	} {
		_, err := load(t, writeProject(t, change(t, "cat items.json", command)))
		assert.NoError(t, err, command)
	}
}

func TestSecretVarsWinsOverEnvironment(t *testing.T) {
	cfg, err := load(t, writeProject(t, minimal), "FABRK_VAR_writer_token=other")
	require.NoError(t, err)
	assert.Equal(t, "s3cret", cfg.Rules[0].Identity.Env["GH_TOKEN"])

	files := maps.Clone(minimal)
	delete(files, "secret.vars")
	cfg, err = load(t, writeProject(t, files), "FABRK_VAR_writer_token=other")
	require.NoError(t, err)
	assert.Equal(t, "other", cfg.Rules[0].Identity.Env["GH_TOKEN"])
}

func TestSecretsAreListed(t *testing.T) {
	files := change(t, `identity "writer"`, `variable "empty" {
  sensitive = true
  default   = ""
}
variable "org" {
  default = "acme"
}
identity "me" {}
identity "writer"`)
	cfg, err := load(t, writeProject(t, files))
	require.NoError(t, err)
	assert.Equal(t, []string{"s3cret"}, cfg.Secrets)
}

func TestTriggerType(t *testing.T) {
	cfg, err := load(t, writeProject(t, change(t, `id       = item.url`, "id = item.url\n type = item.kind")))
	require.NoError(t, err)
	kind, err := cfg.Triggers[0].ItemType.Render(model.Item{Raw: []byte(`{"kind":"ticket"}`)}, "")
	require.NoError(t, err)
	assert.Equal(t, "ticket", kind)
}

func TestOldNamesGiveOneMistakeEach(t *testing.T) {
	files := change(t, `trigger "prs"`, `source "prs"`)
	files["rules.hcl"] = strings.Replace(files["rules.hcl"], "trigger  = trigger.prs", "source = source.prs", 1)
	_, err := load(t, writeProject(t, files))
	require.Error(t, err)
	assert.Len(t, strings.Split(err.Error(), "\n"), 2, err)
}

func TestTriggerFilter(t *testing.T) {
	cfg, err := load(t, writeProject(t, change(t, `id       = item.url`, "id = item.url\n filter = !contains(item.labels, \"wip\")")))
	require.NoError(t, err)
	wanted, err := cfg.Triggers[0].Filter.Match(model.Item{Raw: []byte(`{"labels":["wip"]}`)})
	require.NoError(t, err)
	assert.False(t, wanted)
}

func TestRuleWithAQuestion(t *testing.T) {
	cfg, err := load(t, writeProject(t, change(t, "identity = identity.writer\n  workdir  = \"~/work\"\n  run      = \"echo ${item.url}\"", "question = \"close ${item.name}?\"\n when = item.done")))
	require.NoError(t, err)
	rule := cfg.Rules[0]
	assert.Nil(t, rule.Run)
	text, err := rule.Question.Render(model.Item{Raw: []byte(`{"name":"it's $(x)"}`)}, "")
	require.NoError(t, err, "it is no command, so every text is fine")
	assert.Equal(t, "close it's $(x)?", text)
	assert.Equal(t, `"close ${item.name}?"`, rule.Text.Question)
}

func TestTriggerParent(t *testing.T) {
	cfg, err := load(t, writeProject(t, change(t, `id       = item.url`, "id = item.url\n parent = item.parent_id")))
	require.NoError(t, err)
	require.NotNil(t, cfg.Triggers[0].Parent)
	parent, err := cfg.Triggers[0].Parent.Render(model.Item{Raw: []byte(`{"parent_id":"TASK-1"}`)}, "")
	require.NoError(t, err)
	assert.Equal(t, "TASK-1", parent)
}

func TestRuleText(t *testing.T) {
	cfg, err := load(t, writeProject(t, change(t, `run      = "echo ${item.url}"`, "when = (item.ready &&\n   (item.a || item.b) && !item.c)\n key = item.sha\n run = <<-EOT\n   first\n   second ${item.url}\n EOT\n")))
	require.NoError(t, err)
	text := cfg.Rules[0].Text
	assert.Equal(t, []string{"item.ready", "item.a || item.b", "!item.c"}, lo.Map(text.When, func(part string, _ int) string { return strings.Trim(part, "()") }))
	assert.Equal(t, "item.sha", text.Key)
	assert.Equal(t, `"~/work"`, text.Workdir)
	assert.Regexp(t, `first\n +second \$\{item.url\}`, text.Run)
	assert.Empty(t, text.DoneWhen)
}

func TestTriggerText(t *testing.T) {
	cfg, err := load(t, writeProject(t, change(t, `command  = "cat items.json"`, "driver = \"shop\"\nquery = \"a ${1 + 1}\"")))
	require.NoError(t, err)
	text := lo.SliceToMap(cfg.Triggers[0].Text, func(setting model.Setting) (string, string) { return setting.Name, setting.Text })
	assert.Equal(t, `"a ${1 + 1}"`, text["query"], "as written")
	assert.Equal(t, `"shop"`, text["driver"])
	assert.Equal(t, "identity.writer", text["identity"])
	names := lo.Map(cfg.Triggers[0].Text, func(setting model.Setting, _ int) string { return setting.Name })
	assert.Less(t, lo.IndexOf(names, "driver"), lo.IndexOf(names, "query"), "in the order of the file")
}

func TestFilesAreReadInNameOrder(t *testing.T) {
	files := maps.Clone(minimal)
	rule := func(name string) string {
		return "rule \"" + name + "\" {\n trigger = trigger.prs\n identity = identity.writer\n workdir = \"/\"\n run = \"x\"\n}\n"
	}
	files["z.hcl"] = rule("last")
	files["a.hcl"] = rule("first")
	cfg, err := load(t, writeProject(t, files))
	require.NoError(t, err)
	assert.Equal(t, []string{"first", "review", "last"}, lo.Map(cfg.Rules, func(r model.Rule, _ int) string { return r.Name }))
}

func TestTriggerName(t *testing.T) {
	const command = `command  = "cat items.json"`
	for _, kind := range []string{command, "driver = \"shop\"\nquery = \"a\""} {
		cfg, err := load(t, writeProject(t, change(t, command, kind+"\nname = \"${item.repo}#${item.number}\"")))
		require.NoError(t, err)
		name, err := cfg.Triggers[0].ItemName.Render(model.Item{Raw: []byte(`{"repo":"backend","number":7}`)}, "")
		require.NoError(t, err)
		assert.Equal(t, "backend#7", name)
	}
	cfg, err := load(t, writeProject(t, minimal))
	require.NoError(t, err)
	assert.Nil(t, cfg.Triggers[0].ItemName)
}

func TestSecretsAreKnownInSpiteOfMistakes(t *testing.T) {
	const command = "variable \"printed\" {\n  sensitive = true\n  command = \"echo pr1nted\"\n}\n"
	for name, mistake := range map[string]string{
		"unknown field": "wen = 1\n", "wrong name": "trigger \"x\" {\n  identity = identity.nobody\n}\n", "syntax": "rule \"x\" {\n  when = = 1\n}\n", "open block": "rule \"x\" {\n",
	} {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(minimal)
			files["rules.hcl"] = command + files["rules.hcl"] + mistake
			files["secret.vars"] += "\nundeclared = \"extra\"\n"
			cfg, err := load(t, writeProject(t, files), "FABRK_VAR_other=environ")
			require.Error(t, err)
			assert.Subset(t, cfg.Secrets, []string{"s3cret", "extra", "environ", "pr1nted"})
			assert.Empty(t, cfg.Rules)
		})
	}
}

func TestSecretsOfABrokenSecretFile(t *testing.T) {
	files := maps.Clone(minimal)
	files["secret.vars"] += "\nnext = \"open\nlast = \"value\"\n"
	cfg, err := load(t, writeProject(t, files))
	require.ErrorContains(t, err, "secret.vars")
	assert.Contains(t, cfg.Secrets, "s3cret")
}

func TestSecretIsHiddenBeforeAValueIsCut(t *testing.T) {
	when := &condition{hidden: hiding([]string{"s3cret", `with"quote`})}
	for shift := range 10 {
		text := when.shown(strings.Repeat("x", 195+shift) + "s3cret")
		assert.NotContains(t, text, "s3", shift)
	}
	assert.NotContains(t, when.shown(`"with\"quote"`), "with")
}

func TestReasonHidesASecretThatWouldBeCut(t *testing.T) {
	files := change(t, `workdir  = "~/work"`, "workdir  = \"~/work\"\n  when = item.title == \"x\"")
	cfg, err := load(t, writeProject(t, files))
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]string{"title": strings.Repeat("x", 197) + "s3cret"})
	require.NoError(t, err)
	parts := cfg.Rules[0].When.Explain(model.Item{Raw: raw})
	require.Len(t, parts, 1)
	assert.Contains(t, parts[0].Text, "item.title")
	assert.NotContains(t, parts[0].Text, "xs")
}

func TestHalfAConfigurationIsNoCrash(t *testing.T) {
	text := minimal["rules.hcl"] + "variable \"more\" {\n  sensitive = true\n  default = join(\"\", [for x in [\"a\"] : \"${x}\"])\n}\n"
	files := maps.Clone(minimal)
	for end := range len(text) {
		files["rules.hcl"] = text[:end]
		cfg, err := load(t, writeProject(t, files))
		if err != nil {
			require.Contains(t, cfg.Secrets, "s3cret", text[:end])
		}
	}
}
