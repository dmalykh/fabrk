package main

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVersion(t *testing.T) {
	c := newTerminal(t)
	c.version, c.releases.Version = "v0.10.0", "v0.10.0"
	code, out, errOut := c.call("version")
	assert.Equal(t, 0, code)
	assert.Equal(t, "fabrk v0.10.0\n", out)
	assert.Empty(t, errOut)

	c.releases.Version = "v0.11.0"
	_, out, _ = c.call("--version")
	assert.Contains(t, out, "v0.11.0 is available: go install")

	c.releases.Err = errors.New("offline")
	code, out, errOut = c.call("version")
	assert.Equal(t, 0, code)
	assert.Equal(t, "fabrk v0.10.0\n", out)
	assert.Contains(t, errOut, "offline")
}
