package hcl

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// channeled adds a channel to the minimal configuration, and lets the rule use it.
func channeled(t *testing.T, channel string) map[string]string {
	t.Helper()
	files := change(t, `run      = "echo ${item.url}"`, "run = \"echo\"\nask = channel.owner")
	files["channel.hcl"] = "channel \"owner\" {\n" + channel + "\n}"
	return files
}

func TestChannel(t *testing.T) {
	cfg, err := load(t, writeProject(t, channeled(t, "driver = \"post\"\nidentity = identity.writer\nto = \"me\"")))
	require.NoError(t, err)
	require.Len(t, cfg.Channels, 1)
	assert.Equal(t, "owner", cfg.Rules[0].Ask)
	assert.Equal(t, "post", cfg.Channels[0].Driver)
	assert.JSONEq(t, `{"to":"me"}`, string(cfg.Channels[0].Settings))
	assert.Equal(t, time.Minute, cfg.Channels[0].Every)
	assert.Equal(t, "writer", cfg.Channels[0].Identity.Name)

	cfg, err = load(t, writeProject(t, channeled(t, "send = \"./ask.sh\"\nreceive = \"./answers.sh\"\nidentity = identity.writer\nevery = \"10s\"")))
	require.NoError(t, err)
	channel := cfg.Channels[0]
	assert.Equal(t, []string{"./ask.sh", "./answers.sh", cfg.Dir}, []string{channel.Send, channel.Receive, channel.Dir})
	assert.Equal(t, 10*time.Second, channel.Every)
}

func TestMistakesInAChannel(t *testing.T) {
	const identity = "identity = identity.writer\n"
	for text, problem := range map[string]string{
		`send = "x"`:                                 "identity",
		identity:                                     "a channel needs send or driver",
		identity + `receive = "x"`:                   "a channel needs send or driver",
		identity + `driver = "nope"`:                 `the driver "nope" does not exist, there is: post`,
		identity + `driver = "post"`:                 "channel owner: to is missing",
		identity + "driver = \"post\"\nsend = \"x\"": "a channel has commands or a driver, not both",
		identity + "send = \"x\"\nlabel = \"x\"":     `a channel with commands has no attribute "label"`,
		identity + `send = "x ${var.writer_token}"`:  "the sensitive variable writer_token cannot be used in send",
		identity + `send = "x ${item.url}"`:          "item cannot be used in send",
	} {
		_, err := load(t, writeProject(t, channeled(t, text)))
		assert.ErrorContains(t, err, problem, text)
	}
	files := channeled(t, "")
	delete(files, "channel.hcl")
	_, err := load(t, writeProject(t, files))
	assert.ErrorContains(t, err, "channel.owner is not defined")
}
