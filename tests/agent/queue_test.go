package agent_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

func queuedTexts(messages []llm.Message) []string {
	out := make([]string, 0, len(messages))
	for _, message := range messages {
		out = append(out, message.Text())
	}
	return out
}

func TestQueuedMessagesCanBeEditedRemovedAndCleared(t *testing.T) {
	block := make(chan struct{})
	r := start(t, false, nil, step{text: "blocked", block: block})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "first"))
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)

	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "second"))
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "third"))
	queued := r.agent.Queued()
	require.Equal(t, []string{"second", "third"}, queuedTexts(queued))
	require.NotZero(t, queued[0].Time)

	require.NoError(t, r.agent.UpdateQueued(0, "second edited"))
	queued = r.agent.Queued()
	require.Equal(t, "second edited", queued[0].Text())
	require.Equal(t, llm.OriginTyped, queued[0].Origin)
	require.NotZero(t, queued[0].Time)

	removed, err := r.agent.RemoveQueued(1)
	require.NoError(t, err)
	require.Equal(t, "third", removed.Text())
	require.Equal(t, []string{"second edited"}, queuedTexts(r.agent.Queued()))

	cleared := r.agent.ClearQueued()
	require.Equal(t, []string{"second edited"}, queuedTexts(cleared))
	require.Empty(t, r.agent.Queued())
	require.Empty(t, r.agent.ClearQueued())

	require.Error(t, r.agent.UpdateQueued(0, "x"))
	_, err = r.agent.RemoveQueued(0)
	require.Error(t, err)

	close(block)
	r.settled(t, 1)
}

func TestQueuedEditingRejectsNonUserMessages(t *testing.T) {
	block := make(chan struct{})
	r := start(t, false, nil, step{text: "blocked", block: block})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "first"))
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	r.host.deliver(agent.InboxMessage{Seq: 1, Kind: "notice", Sender: "agent-1", Parts: []string{"finished"}})
	require.Eventually(t, func() bool {
		for _, message := range r.agent.Queued() {
			if message.Origin == llm.OriginNotice {
				return true
			}
		}
		return false
	}, waitFor, tick)

	var noticeIndex int
	for i, message := range r.agent.Queued() {
		if message.Origin == llm.OriginNotice {
			noticeIndex = i
		}
	}
	require.Error(t, r.agent.UpdateQueued(noticeIndex, "rewritten"), "only typed input can be edited")

	notice, err := r.agent.RemoveQueued(noticeIndex)
	require.NoError(t, err)
	require.Equal(t, llm.OriginNotice, notice.Origin)
	require.Empty(t, r.agent.Queued())

	r.host.deliver(agent.InboxMessage{Seq: 2, Kind: "notice", Sender: "agent-1", Parts: []string{"again"}})
	require.Eventually(t, func() bool { return len(r.agent.Queued()) == 1 }, waitFor, tick)
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "draft"))
	cleared := r.agent.ClearQueued()
	require.Len(t, cleared, 1, "clear drops notices but returns user drafts")
	require.Equal(t, "draft", cleared[0].Text())
	require.Empty(t, r.agent.Queued())

	close(block)
	r.settled(t, 1)
	require.WithinDuration(t, time.Now(), time.UnixMilli(cleared[0].Time), time.Minute)
}
