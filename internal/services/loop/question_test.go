package loop

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

// asking is a fixture where the first run asked something.
func asking(t *testing.T, change func(*fixture)) (*fixture, model.Run) {
	t.Helper()
	f := newFixture(t, item("a", "key", "k1", "url", "https://x/1"))
	f.cfg.Channels = []model.Channel{{Name: "owner", Every: 10 * time.Millisecond}}
	f.cfg.Rules[0].Ask = "owner"
	f.cfg.Secrets = []string{"s3cret"}
	if change != nil {
		change(f)
	}
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	f.runner.Ask(run.ID, "A or s3cret?")
	eventually(t, func() bool { return len(f.report(t).Questions) == 1 })
	return f, run
}

func TestQuestionGoesThroughTheChannel(t *testing.T) {
	f, run := asking(t, nil)
	eventually(t, func() bool { return f.report(t).Questions[0].Channel == "owner" })
	time.Sleep(quiet)
	sent := f.channel.Sent()
	require.Len(t, sent, 1, "only once")
	assert.Equal(t, "A or ***?", sent[0].Text)
	assert.Equal(t, "https://x/1", sent[0].Link)
	assert.Equal(t, "sent-"+run.ID, f.store.State().Asking()[0].Sent)
	assert.Len(t, f.runner.Runs(), 1)

	f.channel.Say("unknown", "no")
	f.channel.Say(run.ID, " A ")
	again := f.waitRuns(t, 2)[1]
	require.Len(t, again.Said, 1)
	assert.Equal(t, "A", again.Said[0].Answer)
	eventually(t, func() bool { return len(f.channel.Closed()) == 1 && len(f.store.State().Closing) == 0 })
	f.runner.End(again.ID, 0)
	eventually(t, func() bool { return f.store.State().Entries["review"]["a"].Finished == 1 })
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 2, "an old answer starts nothing")
	assert.Equal(t, []string{"end a asked a question", "ask a A or s3cret?", "answer a A", "end a exit 0"},
		f.events(model.EventEnd, model.EventAsk, model.EventAnswer))
}

func TestAnswerFromTheScreenClosesTheChannel(t *testing.T) {
	f, run := asking(t, nil)
	eventually(t, func() bool { return f.report(t).Questions[0].Channel == "owner" })
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Question: run.ID, Answer: "B"}))
	assert.Equal(t, "B", f.waitRuns(t, 2)[1].Said[0].Answer)
	eventually(t, func() bool { return len(f.channel.Closed()) == 1 })
	assert.Empty(t, f.report(t).Questions)
}

func TestQuestionWithoutAChannel(t *testing.T) {
	f, run := asking(t, func(f *fixture) { f.cfg.Rules[0].Ask = "" })
	time.Sleep(quiet)
	assert.Empty(t, f.channel.Sent())
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Question: run.ID, Answer: "B"}))
	f.waitRuns(t, 2)
	time.Sleep(quiet)
	assert.Empty(t, f.channel.Closed())
}

func TestChannelFailsAndWorksAgain(t *testing.T) {
	f, _ := asking(t, func(f *fixture) { f.channel.Fail(errors.New("no network")) })
	eventually(t, func() bool { return f.report(t).Questions[0].Problem == "no network" })
	f.channel.Fail(nil)
	eventually(t, func() bool { return f.report(t).Questions[0].Channel == "owner" })
	assert.Empty(t, f.report(t).Questions[0].Problem)
}

func TestAnsweredWhileTheChannelFailed(t *testing.T) {
	f, run := asking(t, nil)
	eventually(t, func() bool { return f.report(t).Questions[0].Channel == "owner" })
	f.channel.Fail(errors.New("no network"))
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Question: run.ID, Answer: "B"}))
	f.waitRuns(t, 2)
	eventually(t, func() bool { return len(f.store.State().Closing) == 0 })
	assert.Empty(t, f.channel.Closed(), "it gave up")
}

func TestQuestionSurvivesARestart(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.cfg.Channels, f.cfg.Rules[0].Ask = []model.Channel{{Name: "owner", Every: time.Hour}}, "owner"
	stop := f.run(t)
	run := f.waitRuns(t, 1)[0]
	f.runner.Ask(run.ID, "?")
	eventually(t, func() bool { return len(f.channel.Sent()) == 1 && f.store.State().Asking()[0].Channel != "" })
	stop()
	f.run(t)
	time.Sleep(quiet)
	assert.Len(t, f.channel.Sent(), 1)
	assert.Len(t, f.runner.Runs(), 1)
	assert.Len(t, f.report(t).Questions, 1)
}

func TestQuestionAfterTheStateWasDeleted(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	asked := model.RunStatus{State: model.RunExited, Question: "old?"}
	f.runner.Add(model.Run{ID: "one", Rule: "review", ItemID: "a", Key: "k1"}, asked)
	f.runner.Add(model.Run{ID: "two", Rule: "review", ItemID: "a", Key: "k1"}, asked)
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Questions) == 1 })
	assert.Equal(t, "two", f.report(t).Questions[0].ID, "a later run closed the first one")
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 2)
}

func TestRuleThatOnlyAsks(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1", "url", "https://x/1"))
	f.cfg.Channels = []model.Channel{{Name: "owner", Every: 10 * time.Millisecond}}
	f.cfg.Rules[0].Ask = "owner"
	asks := f.cfg.Rules[0]
	asks.Name, asks.Ask, asks.Run, asks.Workdir, asks.Question = "close", "owner", nil, nil, mock.Text("Close it?")
	f.cfg.Rules = append(f.cfg.Rules, asks)
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	eventually(t, func() bool { return len(f.channel.Sent()) == 1 })
	f.runner.Ask(run.ID, "A or B?")
	eventually(t, func() bool { return len(f.report(t).Questions) == 2 })
	time.Sleep(quiet)
	require.Len(t, f.channel.Sent(), 1, "one question about an item at a time")
	assert.Contains(t, f.report(t).Questions[1].Problem, "another question about this item")

	f.channel.Say(f.channel.Sent()[0].ID, "yes")
	eventually(t, func() bool { return len(f.channel.Sent()) == 2 })
	assert.Equal(t, "A or B?", f.channel.Sent()[1].Text)
	assert.Equal(t, []string{"ask a Close it?", "ask a A or B?", "answer a yes"}, f.events(model.EventAsk, model.EventAnswer))
	assert.Len(t, f.runner.Runs(), 1)
}

func TestFilter(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1", "on", "yes"), item("b", "key", "k1"))
	f.cfg.Triggers[0].Filter = mock.Condition(func(item model.Item) (bool, error) {
		if field(item, "on") == "broken" {
			return false, errors.New("no field x")
		}
		return field(item, "on") == "yes", nil
	})
	f.run(t)
	f.waitRuns(t, 1)
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 1)
	assert.Equal(t, []string{"a"}, f.report(t).Triggers[0].ItemIDs)

	f.answers.set(nil, item("a", "key", "k1", "on", "broken"))
	eventually(t, func() bool { return f.report(t).Triggers[0].Error == "filter: a: no field x" })
	assert.Empty(t, f.events(model.EventGone), "a mistake does not forget the item")
	f.answers.set(nil, item("a", "key", "k1"))
	eventually(t, func() bool { return len(f.events(model.EventGone)) == 1 })
}

func TestReminders(t *testing.T) {
	f, run := asking(t, func(f *fixture) {
		f.cfg.Channels[0].RemindAfter = []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, time.Hour}
	})
	eventually(t, func() bool { return f.store.State().Asking()[0].Reminded == 2 })
	time.Sleep(quiet)
	told := f.channel.Reminders()
	assert.LessOrEqual(t, len(told), 2)
	assert.Equal(t, run.ID+" 2", told[len(told)-1])
	assert.Len(t, f.channel.Sent(), 1)
}
