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
	Type string // for people, for example pr or issue; empty when the source knows none
	Raw  json.RawMessage

	Attention bool // it waits for a person, only for the screen
}

// Label is what people see: the name, or else the id.
func (i Item) Label() string { return cmp.Or(i.Name, i.ID) }

// Title returns the field title of the item when it is a text.
func (i Item) Title() string {
	var fields struct{ Title any }
	if err := json.Unmarshal(i.Raw, &fields); err != nil {
		return ""
	}
	title, _ := fields.Title.(string)
	return title
}

// Poll is the last answer of a source. When OK is false, Items are from an earlier poll.
type Poll struct {
	Started time.Time
	OK      bool
	Items   []Item
}
