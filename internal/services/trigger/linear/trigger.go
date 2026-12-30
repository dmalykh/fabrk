// Package linear gets issues or projects from Linear.
package linear

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/graphql"
)

const (
	defaultURL     = "https://api.linear.app/graphql"
	defaultTimeout = 2 * time.Minute
	keyName        = "LINEAR_API_KEY"
)

var _ core.Driver = (*Trigger)(nil)

// Config has the settings of the Trigger.
type Config struct {
	URL     string // of the GraphQL API, default linear.app
	Timeout time.Duration
	Environ []string
}

// Trigger asks the GraphQL API. The key is LINEAR_API_KEY of the identity.
type Trigger struct {
	logger *slog.Logger
	cfg    Config
	api    graphql.Client
}

func New(logger *slog.Logger, cfg Config) *Trigger {
	cfg.URL = cmp.Or(cfg.URL, defaultURL)
	cfg.Timeout = cmp.Or(cfg.Timeout, defaultTimeout)
	return &Trigger{logger: logger.With("service", "linear"), cfg: cfg, api: graphql.Client{Service: "Linear", URL: cfg.URL}}
}

// settings are the attributes of the trigger block. Both are filters of Linear's API, and Linear checks what is in them.
type settings struct {
	Issues   map[string]any `json:"issues"`
	Projects map[string]any `json:"projects"`
}

func parse(raw json.RawMessage) (settings, error) {
	var set settings
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&set); err != nil {
		if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return set, fmt.Errorf("%s cannot be a %s", wrong.Field, wrong.Value)
		}
		return set, fmt.Errorf("linear: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	switch {
	case (set.Issues == nil) == (set.Projects == nil):
		return set, errors.New("set issues or projects, one of them")
	case len(set.Issues)+len(set.Projects) == 0:
		return set, errors.New("the filter is empty, so it would find the whole workspace")
	}
	return set, nil
}

// Check finds mistakes in the settings.
func (s *Trigger) Check(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// Poll returns everything that the filter finds, or an error: never a part of it.
func (s *Trigger) Poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, s.cfg.Timeout, fmt.Errorf("the answer of Linear took longer than %s", s.cfg.Timeout))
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
	key := keyOf(src.Identity.Environ(s.cfg.Environ))
	if key == "" {
		return nil, fmt.Errorf("the identity %s has no %s", src.Identity.Name, keyName)
	}
	query, filter, read := issueQuery, set.Issues, readIssue
	if set.Projects != nil {
		query, filter, read = projectQuery, set.Projects, readProject
	}
	variables := map[string]any{"filter": filter}
	items := []model.Item{}
	for {
		var got struct{ Found list[json.RawMessage] }
		if err := s.api.Ask(ctx, key, query, variables, &got); err != nil {
			return nil, err
		}
		for _, node := range got.Found.Nodes {
			item, err := newItem(node, read, src.ID)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		if !got.Found.PageInfo.HasNextPage {
			return items, nil
		}
		variables["after"] = got.Found.PageInfo.EndCursor
	}
}

// keyOf: the last one counts, as for a command.
func keyOf(environ []string) string {
	entry, _, _ := lo.FindLastIndexOf(environ, func(entry string) bool { return strings.HasPrefix(entry, keyName+"=") })
	return strings.TrimPrefix(entry, keyName+"=")
}

func newItem(node json.RawMessage, read func(json.RawMessage) (model.Item, error), id model.Template) (model.Item, error) {
	item, err := read(node)
	if err != nil {
		return model.Item{}, err
	}
	if id == nil {
		return item, nil
	}
	own, err := id.Render(item, "")
	if err != nil {
		return model.Item{}, fmt.Errorf("id of %s: %w", item.ID, err)
	}
	if own == "" {
		return model.Item{}, fmt.Errorf("the id of %s is empty", item.ID)
	}
	item.ID = own
	return item, nil
}
