package mask

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMask(t *testing.T) {
	var out bytes.Buffer
	writer := NewWriter(&out)
	writer.Add([]string{"abc", "", "abcdef"})

	written, err := writer.Write([]byte("x abcdef abc y"))
	require.NoError(t, err)
	assert.Equal(t, 14, written)
	assert.Equal(t, "x *** *** y", out.String(), "the longest secret first")

	writer.Add([]string{"new"})
	_, err = writer.Write([]byte(" new abc"))
	require.NoError(t, err)
	assert.Equal(t, "x *** *** y *** ***", out.String())
}
