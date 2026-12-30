package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	firstLook = time.Hour // after a run that found its item not ready
	lastLook  = 24 * time.Hour
)

// postpone is for a run that could not begin its work. It is no failure, so it needs none of the retries. The pause grows with every time before.
func (d *decision) postpone(entry model.Entry, reason string, before int) model.Entry {
	entry.Failures, entry.LastFailure = 0, ""
	pause := firstLook
	for range min(before, 10) {
		pause = min(2*pause, lastLook)
	}
	entry.RetryAt = d.in.Now.Add(pause)
	entry.NotReady = model.NotReady{Reason: reason, Times: before + 1, Since: d.in.Now}
	return entry
}

// becameReady says if an item that was not ready can start: its time came, or somebody changed it. The run itself can change it too,
// so only what differs from the first poll after the run counts. A field that changes all the time must not start it at every poll,
// so there is always the first of retry_pauses in between.
func (d *decision) becameReady(rule model.Rule, item model.Item) bool {
	entry := d.entry(rule.Name, item.ID)
	seen := fingerprint(item)
	if entry.NotReady.Seen == "" {
		entry.NotReady.Seen = seen
		d.setEntry(rule.Name, item.ID, entry)
	}
	if !d.in.Now.Before(entry.RetryAt) {
		return true
	}
	if entry.NotReady.Seen == seen {
		return false
	}
	pauseEnds := entry.NotReady.Since.Add(d.in.Config.RetryPauses[0])
	d.wakeAt(pauseEnds)
	return !d.in.Now.Before(pauseEnds)
}

func fingerprint(item model.Item) string {
	sum := sha256.Sum256(item.Raw)
	return hex.EncodeToString(sum[:8])
}
