package mask

import (
	"bytes"
	"io"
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

func TestHideEnd(t *testing.T) {
	writer := NewWriter(io.Discard)
	assert.Equal(t, "text", writer.HideEnd("text"))
	writer.Add([]string{"s3cret-value"})
	assert.Equal(t, "a ***", writer.HideEnd("a s3cret-va"))
	assert.Equal(t, "a s3c", writer.HideEnd("a s3c"), "too short to say anything")
	assert.Equal(t, "a s3cret-value b", writer.HideEnd("a s3cret-value b"))
	assert.Equal(t, "", writer.HideEnd(""))
}
