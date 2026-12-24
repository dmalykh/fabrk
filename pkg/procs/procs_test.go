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
	for _, text := range []string{"", "x", "0\nnow", "-5\nnow", strconv.Itoa(os.Getpid()), strconv.Itoa(os.Getpid()) + "\nMon Jan  1 00:00:00 2001"} {
		_, ok := Parse(text)
		assert.False(t, ok, text)
	}
}

func TestLinuxStart(t *testing.T) {
	const stat = "42 (a (strange) name) S 1 42 42 0 -1 4194560 100 0 0 0 1 2 0 0 20 0 1 0 987654 1000 200 18446744073709551615"
	assert.Equal(t, "987654", startTicks(stat))
	for _, text := range []string{"", "42 (x) S 1", "no bracket"} {
		assert.Empty(t, startTicks(text), text)
	}
}
