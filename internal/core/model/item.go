package model

import (
	"encoding/json"
	"time"
)

// Item is one thing that a source printed.
type Item struct {
	ID  string
	Raw json.RawMessage
}

// Poll is the last answer of a source. When OK is false, Items are from an earlier poll.
type Poll struct {
	Started time.Time
	OK      bool
	Items   []Item
}
