package procs

import (
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParse(t *testing.T) {
	pid, ok := Parse(Describe(os.Getpid()))
	assert.True(t, ok)
	assert.Equal(t, os.Getpid(), pid)
	for _, text := range []string{"", "x", "1\nnow", "-5\nnow", strconv.Itoa(os.Getpid()), strconv.Itoa(os.Getpid()) + "\nMon Jan  1 00:00:00 2001"} {
		_, ok := Parse(text)
		assert.False(t, ok, text)
	}
}
