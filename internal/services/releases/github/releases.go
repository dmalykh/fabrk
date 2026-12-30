// Package github finds the newest release of fabrk on GitHub.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"golang.org/x/mod/semver"

	"github.com/dmalykh/fabrk/internal/core"
)

const (
	timeout   = 5 * time.Second
	maxAnswer = 1 << 20
)

var _ core.Releases = (*Releases)(nil)

// Config has the settings of Releases.
type Config struct {
	URL string // of the newest release in the API
}

// Releases asks without a token, because the releases are public.
type Releases struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Releases {
	return &Releases{logger: logger.With("service", "releases"), cfg: cfg}
}

func (r *Releases) Latest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.cfg.URL, nil)
	if err != nil {
		return "", fmt.Errorf("ask for the newest release: %w", err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "fabrk")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("ask for the newest release: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ask for the newest release: GitHub answered %s", response.Status)
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxAnswer)).Decode(&release); err != nil {
		return "", fmt.Errorf("read the newest release: %w", err)
	}
	if !semver.IsValid(release.Tag) { // it is shown in the terminal
		return "", fmt.Errorf("read the newest release: %q is not a version", release.Tag)
	}
	r.logger.DebugContext(ctx, "newest release", "version", release.Tag)
	return release.Tag, nil
}
