package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLink(t *testing.T) {
	for name, test := range map[string]struct {
		item Item
		want string
	}{
		"field url":        {Item{ID: "a", Raw: []byte(`{"url":"https://x/1"}`)}, "https://x/1"},
		"before the id":    {Item{ID: "https://x/2", Raw: []byte(`{"url":"https://x/1"}`)}, "https://x/1"},
		"id":               {Item{ID: "https://x/2", Raw: []byte(`{"url":7}`)}, "https://x/2"},
		"nothing":          {Item{ID: "a", Raw: []byte(`{"title":"t"}`)}, ""},
		"not for browsers": {Item{ID: "file:///x", Raw: []byte(`{"url":"file:///y"}`)}, ""},
	} {
		assert.Equal(t, test.want, test.item.Link(), name)
	}
}
