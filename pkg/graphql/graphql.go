// Package graphql asks a GraphQL API over HTTP.
package graphql

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	maxAnswer    = 64 << 20
	maxErrorText = 500
)

// Client asks one API.
type Client struct {
	Service string // its name in errors
	URL     string
}

type answer struct {
	Data    json.RawMessage
	Message string // of an HTTP error
	Errors  []struct{ Message string }
}

// Ask writes the data of the answer to into. An answer with errors is an error, also when it has data.
func (c Client) Ask(ctx context.Context, authorization, query string, variables map[string]any, into any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return fmt.Errorf("write the question: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("ask %s: %w", c.Service, err)
	}
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "fabrk")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("ask %s: %w", c.Service, err)
	}
	defer func() { _ = response.Body.Close() }()

	text, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("read the answer of %s: %w", c.Service, err)
	}
	var got answer
	err = json.Unmarshal(text, &got)
	var message string
	if len(got.Errors) > 0 {
		message = got.Errors[0].Message
	}
	switch {
	case response.StatusCode != http.StatusOK:
		return fmt.Errorf("%s answered %s: %s", c.Service, response.Status, short(cmp.Or(got.Message, message)))
	case err != nil:
		return fmt.Errorf("read the answer of %s: %w", c.Service, err)
	case len(got.Errors) > 0:
		return fmt.Errorf("%s answered: %s", c.Service, short(message))
	case len(got.Data) == 0 || string(got.Data) == "null":
		return fmt.Errorf("%s answered with no data", c.Service)
	}
	if err := json.Unmarshal(got.Data, into); err != nil {
		return fmt.Errorf("read the answer of %s: %w", c.Service, err)
	}
	return nil
}

func short(text string) string { return strings.ToValidUTF8(text[:min(len(text), maxErrorText)], "") }
