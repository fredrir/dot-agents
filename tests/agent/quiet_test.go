package agent_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

// TestInboxBurstBecomesOneMessage covers the noisy case of many settlement
// notices arriving together: one pull must start one turn, not ten.
func TestInboxBurstBecomesOneMessage(t *testing.T) {
	r := start(t, false, nil, step{text: "noted"})
	notices := make([]agent.InboxMessage, 0, 10)
	seqs := make([]int64, 0, 10)
	for i := range 10 {
		seq := int64(i + 1)
		seqs = append(seqs, seq)
		notices = append(notices, agent.InboxMessage{
			Seq: seq, Kind: "notice", Sender: "agent-1", Parts: []string{"child finished " + strconv.Itoa(i)},
		})
	}
	r.host.deliverAll(notices...)
	r.settled(t, 1)

	messages := userMessages(r.host.transcript("session"))
	require.Len(t, messages, 1, "ten notices from one sender are one model message")
	require.Equal(t, llm.OriginNotice, messages[0].Origin)
	require.Equal(t, "agent-1", messages[0].Sender)
	require.Len(t, messages[0].Parts, 10, "every notice is kept as its own part")
	require.Contains(t, messages[0].Text(), "child finished 9")
	require.Eventually(t, func() bool { return len(r.host.acked) == 10 }, waitFor, tick)
	require.Equal(t, seqs, r.host.acked, "every grouped message is acked")
}

// TestInboxGroupsKeepSendersSeparate makes sure grouping never invents a
// message from several senders: the transcript block shows one sender.
func TestInboxGroupsKeepSendersSeparate(t *testing.T) {
	r := start(t, false, nil, step{text: "noted"}, step{text: "noted"})
	r.host.deliverAll(
		agent.InboxMessage{Seq: 1, Kind: "notice", Sender: "agent-1", Parts: []string{"one"}},
		agent.InboxMessage{Seq: 2, Kind: "notice", Sender: "agent-2", Parts: []string{"two"}},
		agent.InboxMessage{Seq: 3, Kind: "notice", Sender: "agent-1", Parts: []string{"three"}},
	)
	r.settled(t, 1)
	require.Eventually(t, func() bool { return len(userMessages(r.host.transcript("session"))) == 2 }, waitFor, tick)

	messages := userMessages(r.host.transcript("session"))
	require.Equal(t, "agent-1", messages[0].Sender)
	require.Equal(t, []string{"one", "three"}, messageTexts(messages[0]))
	require.Equal(t, "agent-2", messages[1].Sender)
	require.Equal(t, []string{"two"}, messageTexts(messages[1]))
	require.Eventually(t, func() bool { return len(r.host.acked) == 3 }, waitFor, tick)
	require.Equal(t, []int64{1, 3, 2}, r.host.acked, "acks follow pull order")
}

func userMessages(messages []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(messages))
	for _, message := range messages {
		if message.Role == llm.RoleUser {
			out = append(out, message)
		}
	}
	return out
}

func messageTexts(message llm.Message) []string {
	out := make([]string, 0, len(message.Parts))
	for _, part := range message.Parts {
		out = append(out, part.Text)
	}
	return out
}

// TestLargeInboxBurstKeepsOneTurnPerPull is the shape of the real noise: a
// parent collecting results from many children.
func TestLargeInboxBurstKeepsOneTurnPerPull(t *testing.T) {
	r := start(t, false, nil, step{text: "collected"})
	notices := make([]agent.InboxMessage, 0, 20)
	for i := range 20 {
		notices = append(notices, agent.InboxMessage{
			Seq: int64(i + 1), Kind: "notice", Sender: fmt.Sprintf("agent-%d", i%4), Parts: []string{"result"},
		})
	}
	r.host.deliverAll(notices...)
	r.settled(t, 1)
	require.Eventually(t, func() bool { return len(userMessages(r.host.transcript("session"))) == 4 }, waitFor, tick)

	messages := userMessages(r.host.transcript("session"))
	require.Len(t, messages, 4, "one message per sender")
	require.Eventually(t, func() bool { return len(r.host.acked) == 20 }, waitFor, tick)
}
