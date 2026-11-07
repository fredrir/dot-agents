package agent_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
)

func TestRewindConversationKeepsZeroAllAndMiddle(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, truncate: true,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "first done"},
			{text: "second done"},
		},
	})
	r.submit("first")
	r.settled(t, 1)
	r.submit("second")
	r.settled(t, 2)

	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Len(t, r.agent.Messages(), 6)
	require.Len(t, r.agent.Checkpoints(), 1)

	// Keep everything: the hook still runs so persistence matches memory.
	result, err := r.agent.RewindConversation(context.Background(), 6)
	require.NoError(t, err)
	require.Equal(t, 6, result.Messages)
	require.Zero(t, result.Checkpoints)
	require.True(t, result.TranscriptTruncated)
	require.Equal(t, int64(6), result.TranscriptSeq)
	require.Len(t, r.agent.Messages(), 6)

	// Keep through the first turn (message 4 starts the second user turn).
	result, err = r.agent.RewindConversation(context.Background(), 4)
	require.NoError(t, err)
	require.Equal(t, 4, result.Messages)
	require.Zero(t, result.Checkpoints)
	require.Equal(t, int64(4), result.TranscriptSeq)
	kept := r.agent.Messages()
	require.Len(t, kept, 4)
	require.Equal(t, "first done", kept[3].Text())
	require.Equal(t, llm.PartToolCall, kept[1].Parts[0].Kind)
	require.Equal(t, llm.PartToolResult, kept[2].Parts[0].Kind)
	require.Equal(t, kept[1].Parts[0].ID, kept[2].Parts[0].ID, "tool call and result stay together")

	// Keep nothing.
	result, err = r.agent.RewindConversation(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, 0, result.Messages)
	require.Zero(t, result.Checkpoints)
	require.Equal(t, int64(0), result.TranscriptSeq)
	require.Empty(t, r.agent.Messages())

	// Conversation rewind never touches files or checkpoints.
	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Len(t, r.agent.Checkpoints(), 1)

	calls := r.trunc.calls()
	require.Len(t, calls, 3)
	require.Equal(t, []int64{6, 4, 0}, []int64{calls[0].afterSeq, calls[1].afterSeq, calls[2].afterSeq})
	for _, call := range calls {
		require.Equal(t, "session", call.session)
	}
}

func TestRewindConversationClampsAndWorksWithoutTranscriptHook(t *testing.T) {
	r := newSafety(t, safetyArgs{
		dir: t.TempDir(),
		steps: []step{
			{text: "one"},
			{text: "two"},
		},
	})
	r.submit("a")
	r.settled(t, 1)
	r.submit("b")
	r.settled(t, 2)
	require.Len(t, r.agent.Messages(), 4)

	result, err := r.agent.RewindConversation(context.Background(), 999)
	require.NoError(t, err)
	require.Equal(t, 4, result.Messages, "keep count is clamped to the conversation length")
	require.False(t, result.TranscriptTruncated)
	require.Zero(t, result.TranscriptSeq)
	require.Len(t, r.agent.Messages(), 4)

	result, err = r.agent.RewindConversation(context.Background(), -5)
	require.NoError(t, err)
	require.Equal(t, 0, result.Messages, "negative counts clamp to zero")
	require.False(t, result.TranscriptTruncated)
	require.Empty(t, r.agent.Messages())
}

func TestRewindConversationRefusesWhileRunning(t *testing.T) {
	block := make(chan struct{})
	r := newSafety(t, safetyArgs{dir: t.TempDir(), steps: []step{{text: "blocked", block: block}}})
	r.submit("wait")
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)

	_, err := r.agent.RewindConversation(context.Background(), 0)
	require.ErrorContains(t, err, "running")
	require.Len(t, r.agent.Messages(), 1, "a refused rewind changes nothing")

	close(block)
	r.settled(t, 1)
}

func TestConversationTargetsUsesHumanUserMessages(t *testing.T) {
	assistant := func(text string) llm.Message {
		return llm.Message{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: text}}}
	}
	history := []llm.Message{
		llm.UserText(llm.OriginTyped, "", "hello"), // 0, target
		assistant("hi"), // 1
		llm.UserText(llm.OriginNotice, "agent-1", "finished"), // 2, not human
		assistant("noted"), // 3
		llm.UserText(llm.OriginTask, "lead", "do work"),        // 4, not human
		llm.UserText(llm.OriginUser, "", "with an attachment"), // 5, target
		llm.UserText(llm.OriginTyped, "", "again"),             // 6, target
	}
	r := launch(t, false, nil, history)
	require.Equal(t, []int{0, 5, 6, 7}, r.agent.ConversationTargets())

	result, err := r.agent.RewindConversation(context.Background(), 5)
	require.NoError(t, err)
	require.Equal(t, 5, result.Messages)
	require.Len(t, r.agent.Messages(), 5)
}
