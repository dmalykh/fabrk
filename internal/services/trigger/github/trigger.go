// Package github gets issues or PRs from a GitHub search.
package github

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/graphql"
)

const (
	defaultURL     = "https://api.github.com/graphql"
	defaultTimeout = 2 * time.Minute
	maxResults     = 1000 // GitHub never returns more for one search
)

var (
	_ core.Driver = (*Trigger)(nil)

	issuePattern = regexp.MustCompile(`(^|\s)(is|type):issue(\s|$)`)
	prPattern    = regexp.MustCompile(`(^|\s)(is|type):pr(\s|$)`)
	scopePattern = regexp.MustCompile(`(^|\s)(org|repo|user):`)
)

// Config has the settings of the Trigger.
type Config struct {
	URL     string // of the GraphQL API, default github.com
	Timeout time.Duration
	Environ []string
}

// Trigger asks the GraphQL API. The token is GH_TOKEN or GITHUB_TOKEN of the identity.
type Trigger struct {
	logger *slog.Logger
	cfg    Config
	api    graphql.Client
}

func New(logger *slog.Logger, cfg Config) *Trigger {
	cfg.URL = cmp.Or(cfg.URL, defaultURL)
	cfg.Timeout = cmp.Or(cfg.Timeout, defaultTimeout)
	return &Trigger{logger: logger.With("service", "github"), cfg: cfg, api: graphql.Client{Service: "GitHub", URL: cfg.URL}}
}

// settings are the attributes of the trigger block.
type settings struct {
	Query    string `json:"query"`
	Reviewer string `json:"reviewer"` // whose review counts; empty: of everybody who can push, but not the author's
	Project  int    `json:"project"`  // the number of the board that gives the status
}

func parse(raw json.RawMessage) (settings, error) {
	var set settings
	var before map[string]json.RawMessage
	if err := json.Unmarshal(raw, &before); err == nil && lo.SomeBy([]string{"question_label", "questions", "owner"}, func(name string) bool { return lo.HasKey(before, name) }) {
		return set, errors.New("question_label, questions and owner are not settings of a trigger any more: a rule asks with a channel, see docs/channels.md")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&set); err != nil {
		if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return set, fmt.Errorf("%s cannot be a %s", wrong.Field, wrong.Value)
		}
		return set, fmt.Errorf("github: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	switch {
	case set.Query == "":
		return set, errors.New("query is missing")
	case issuePattern.MatchString(set.Query) == prPattern.MatchString(set.Query):
		return set, errors.New("query must have is:issue or is:pr, one of them")
	case !scopePattern.MatchString(set.Query):
		return set, errors.New("query has no org:, repo: or user:, so it would search all of GitHub")
	case set.isPR() && set.Project != 0:
		return set, errors.New("project is only for issues")
	case !set.isPR() && set.Reviewer != "":
		return set, errors.New("reviewer is only for PRs")
	}
	return set, nil
}

func (s settings) isPR() bool { return prPattern.MatchString(s.Query) }

// Check finds mistakes in the settings.
func (s *Trigger) Check(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// Poll returns all results of the search, or an error: never a part of them.
func (s *Trigger) Poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, s.cfg.Timeout, fmt.Errorf("GitHub took longer than %s", s.cfg.Timeout))
	defer cancel()
	items, err := s.poll(ctx, src)
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return nil, fmt.Errorf("trigger %s: %w", src.Name, err)
	}
	s.logger.DebugContext(ctx, "polled", "trigger", src.Name, "items", len(items))
	return items, nil
}

func (s *Trigger) poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	set, err := parse(src.Settings)
	if err != nil {
		return nil, err
	}
	token := tokenOf(src.Identity.Environ(s.cfg.Environ))
	if token == "" {
		return nil, fmt.Errorf("the identity %s has no GH_TOKEN", src.Identity.Name)
	}
	items := []model.Item{}
	for after := ""; ; {
		found, err := s.search(ctx, token, set, after)
		if err != nil {
			return nil, err
		}
		if found.IssueCount > maxResults {
			return nil, fmt.Errorf("the query finds %d items, but GitHub returns only %d: make it narrower", found.IssueCount, maxResults)
		}
		for _, node := range found.Nodes {
			item, err := newItem(node, set, src.ID)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		if !found.PageInfo.HasNextPage {
			return items, nil
		}
		after = found.PageInfo.EndCursor
	}
}

func tokenOf(environ []string) string {
	for _, name := range []string{"GH_TOKEN=", "GITHUB_TOKEN="} {
		// The last one counts, as for a command.
		entry, _, _ := lo.FindLastIndexOf(environ, func(entry string) bool { return strings.HasPrefix(entry, name) })
		if token := strings.TrimPrefix(entry, name); token != "" {
			return token
		}
	}
	return ""
}

type search struct {
	IssueCount int
	PageInfo   struct {
		HasNextPage bool
		EndCursor   string
	}
	Nodes []json.RawMessage // issues or PRs
}

func (s *Trigger) search(ctx context.Context, token string, set settings, after string) (search, error) {
	variables := map[string]any{"query": set.Query}
	if after != "" {
		variables["after"] = after
	}
	var got struct{ Search search }
	err := s.api.Ask(ctx, "Bearer "+token, lo.Ternary(set.isPR(), prQuery, askForIssues(set.Project)), variables, &got)
	return got.Search, err
}

func nameOf(repo string, number int) string { return fmt.Sprintf("%s#%d", repo, number) }

func newItem(node json.RawMessage, set settings, id model.Template) (model.Item, error) {
	var (
		fields any
		url    string
		name   string
		kind   string
		parent string
		err    error
	)
	if set.isPR() {
		var from prNode
		err = json.Unmarshal(node, &from)
		fields, url = newPR(from, set.Reviewer, time.Now()), from.URL
		name, kind = nameOf(from.Repository.Name, from.Number), "pr"
		parent = from.parent()
	} else {
		var from issueNode
		err = json.Unmarshal(node, &from)
		fields, url = newIssue(from, set.Project), from.URL
		name, kind = nameOf(from.Repository.Name, from.Number), "issue"
		parent = from.Parent.URL
	}
	if err != nil {
		return model.Item{}, fmt.Errorf("read the answer of GitHub: %w", err)
	}
	if url == "" {
		return model.Item{}, errors.New("GitHub answered with an item without a URL")
	}
	item := model.Item{ID: url, Name: name, Type: kind, Parent: parent}
	if item.Raw, err = json.Marshal(fields); err != nil {
		return model.Item{}, fmt.Errorf("write %s: %w", url, err)
	}
	if id == nil {
		return item, nil
	}
	if item.ID, err = id.Render(item, ""); err != nil {
		return model.Item{}, fmt.Errorf("id of %s: %w", url, err)
	}
	if item.ID == "" {
		return model.Item{}, fmt.Errorf("the id of %s is empty", url)
	}
	return item, nil
}
