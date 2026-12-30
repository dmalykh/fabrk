package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReminder(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	channel := Channel{RemindAfter: []time.Duration{time.Hour, 24 * time.Hour}}
	question := Question{Asked: at.Add(-time.Hour), SentAt: at}
	assert.Zero(t, channel.Reminder(question, at.Add(59*time.Minute)))
	assert.Equal(t, 1, channel.Reminder(question, at.Add(time.Hour)))
	assert.Equal(t, 2, channel.Reminder(question, at.Add(100*time.Hour)), "only one after a long sleep")
	question.Reminded = 1
	assert.Zero(t, channel.Reminder(question, at.Add(2*time.Hour)))
	assert.Equal(t, 2, channel.Reminder(question, at.Add(24*time.Hour)))
	question.Reminded = 2
	assert.Zero(t, channel.Reminder(question, at.Add(100*time.Hour)))
	assert.Zero(t, Channel{}.Reminder(question, at.Add(100*time.Hour)))
	question = Question{Asked: at}
	assert.Equal(t, 1, channel.Reminder(question, at.Add(time.Hour)))
}
