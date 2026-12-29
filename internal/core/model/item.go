package model

import (
	"cmp"
	"encoding/json"
	"strings"
	"time"

	"github.com/samber/lo"
)

// Item is one thing that a source printed.
type Item struct {
	ID   string
	Name string // for people, empty when the source knows none
	Type string // for people, for example pr or issue; empty when the source knows none
	Raw  json.RawMessage

	Attention bool   // it waits for a person, only for the screen
	Todo      string // what this person should do, empty when nobody said it
	Parent    string // id of the item it belongs to, only for the screen; that item can be unknown

	Runs Outcomes // of the other rules, nil when no rule of the source uses them
}

// Label is what people see: the name, or else the id.
func (i Item) Label() string { return cmp.Or(i.Name, i.ID) }

// Link returns the page of the item: the field url, or else an id that is one.
func (i Item) Link() string {
	var fields struct{ URL any }
	_ = json.Unmarshal(i.Raw, &fields) // an item without fields can still have an id
	link, _ := fields.URL.(string)
	found, _ := lo.Find([]string{link, i.ID}, func(text string) bool {
		return strings.HasPrefix(text, "https://") || strings.HasPrefix(text, "http://")
	})
	return found
}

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
