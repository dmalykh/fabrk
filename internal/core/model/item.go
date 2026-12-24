package model

import (
	"cmp"
	"encoding/json"
	"time"
)

// Item is one thing that a source printed.
type Item struct {
	ID   string
	Name string // for people, empty when the source knows none
	Raw  json.RawMessage
}

// Label is what people see: the name, or else the id.
func (i Item) Label() string { return cmp.Or(i.Name, i.ID) }

// Poll is the last answer of a source. When OK is false, Items are from an earlier poll.
type Poll struct {
	Started time.Time
	OK      bool
	Items   []Item
}
