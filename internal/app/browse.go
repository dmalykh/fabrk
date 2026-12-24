package app

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"time"

	"github.com/samber/lo"
)

const browserPause = 3 * time.Second // some systems wait here until the browser is closed

// Browse opens a page in the browser of the user. A link can come from anywhere, so only links to the web are opened.
func Browse(ctx context.Context, link string) error {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" || !lo.Contains([]string{"http", "https"}, parsed.Scheme) {
		return fmt.Errorf("this is not a link to a web page: %q", link)
	}
	cmd := exec.Command(lo.Ternary(runtime.GOOS == "darwin", "open", "xdg-open"), link) //nolint:gosec,noctx // the link is checked, and the browser outlives the screen
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", link, err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			return fmt.Errorf("open %s: %w", link, err)
		}
	case <-time.After(browserPause):
	case <-ctx.Done():
	}
	return nil
}

// Browse is the same for the screen.
func (m *Monitor) Browse(ctx context.Context, link string) error { return Browse(ctx, link) }
