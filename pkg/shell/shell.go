// Package shell runs a short bash command and returns what it prints.
package shell

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	maxErrorOutput = 500
	minSecret      = 8 // shorter values are settings, not tokens
	pipeDelay      = time.Second
)

// Command is a text for bash. It fails when any part of a pipe does.
type Command struct {
	Text    string
	Dir     string
	Environ []string
	Input   io.Reader         // nil for none
	Private map[string]string // values that an error never shows
	Timeout time.Duration
}

// Run ends the whole process group when the time is over.
func (c Command) Run(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, c.Timeout, fmt.Errorf("the command took longer than %s", c.Timeout))
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "bash", "-o", "pipefail", "-c", c.Text)
	cmd.Dir, cmd.Env, cmd.Stdin = c.Dir, c.Environ, c.Input
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = pipeDelay

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return nil, fmt.Errorf("%w%s", err, c.lastWords(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func (c Command) lastWords(text string) string {
	for _, value := range c.Private {
		if len(value) >= minSecret {
			text = strings.ReplaceAll(text, value, "***")
		}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	return ": " + strings.ToValidUTF8(text[max(0, len(text)-maxErrorOutput):], "")
}
