package transcript_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func reply(parts ...llm.Part) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopEnd, Parts: parts}
}

func TestCommittedReplyReplacesStreamedBlocks(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Thinking(0, "hm")
	feed.Text(1, "Hel")
	feed.Text(1, "lo")
	require.Len(t, feed.Blocks(), 2)
	require.Equal(t, "Hello", feed.Blocks()[1].(*transcript.Prose).Text)

	feed.Commit(reply(llm.Part{Kind: llm.PartThinking, Text: "hm"}, llm.Part{Kind: llm.PartText, Text: "Hello"}))
	blocks := feed.Blocks()
	require.Len(t, blocks, 2)
	require.False(t, blocks[1].(*transcript.Prose).Streaming)
	require.False(t, blocks[0].(*transcript.Thinking).Streaming)
}

func TestToolResultsFinishTheirCall(t *testing.T) {
	feed := transcript.NewFeed()
	call := llm.Part{Kind: llm.PartToolCall, ID: "c1", Name: "read", Label: "main.go"}
	feed.Commit(reply(call))
	tool := feed.Blocks()[0].(*transcript.Tool)
	require.True(t, tool.Running)

	feed.Commit(llm.ToolResult(call, "1\tpackage main", "1 lines", false))
	require.False(t, tool.Running)
	require.Equal(t, "1 lines", tool.Summary)
}

func TestQueuedInputStaysLastUntilCommitted(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Commit(llm.UserText(llm.OriginTyped, "", "first"))
	feed.Queue("second")
	feed.Text(0, "streaming")
	blocks := feed.Blocks()
	require.True(t, blocks[len(blocks)-1].(*transcript.User).Pending)

	feed.Commit(reply(llm.Part{Kind: llm.PartText, Text: "streaming"}))
	feed.Commit(llm.UserText(llm.OriginTyped, "", "second"))
	blocks = feed.Blocks()
	require.Len(t, blocks, 3)
	require.False(t, blocks[2].(*transcript.User).Pending)
}

func TestIdentityIsHiddenAndNoticesNameTheirSender(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Reset([]llm.Message{
		llm.UserText(llm.OriginIdentity, "", "You are the root agent."),
		llm.UserText(llm.OriginNotice, "agent-1", "finished"),
	})
	blocks := feed.Blocks()
	require.Len(t, blocks, 1)
	require.Equal(t, "agent-1", blocks[0].(*transcript.Notice).Sender)
}

func TestSettleStopsSpinnersOfUnansweredCalls(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Commit(reply(llm.Part{Kind: llm.PartToolCall, ID: "c1", Name: "bash"}))
	feed.Settle()
	tool := feed.Blocks()[0].(*transcript.Tool)
	require.False(t, tool.Running)
	require.True(t, tool.Failed)
}

func TestFailedRepliesShowTheirError(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Commit(llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopError, Error: "429 Too Many Requests"})
	require.Equal(t, "429 Too Many Requests", feed.Blocks()[0].(*transcript.Failure).Text)
}

func thinkingPart(text string) llm.Part { return llm.Part{Kind: llm.PartThinking, Text: text} }

func boolp(v bool) *bool { return &v }

func TestExpandedThinkingStaysOpenWhenCommitted(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Thinking(0, "hm")
	live := feed.Blocks()[0].(*transcript.Thinking)
	live.Toggle(transcript.Context{})
	require.NotNil(t, live.Open)
	require.True(t, *live.Open)
	live.Started = time.Now().Add(-3 * time.Second)

	feed.Commit(reply(thinkingPart("hm")))
	committed := feed.Blocks()[0].(*transcript.Thinking)
	require.False(t, committed.Streaming)
	require.NotNil(t, committed.Open)
	require.True(t, *committed.Open)
	require.GreaterOrEqual(t, committed.Took, 3*time.Second)
}

func TestCollapsedThinkingStaysClosedWhenCommitted(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Thinking(0, "hm")
	live := feed.Blocks()[0].(*transcript.Thinking)
	live.Toggle(transcript.Context{}) // expand
	live.Toggle(transcript.Context{}) // collapse again, now an explicit override
	require.NotNil(t, live.Open)
	require.False(t, *live.Open)

	feed.Commit(reply(thinkingPart("hm")))
	committed := feed.Blocks()[0].(*transcript.Thinking)
	require.NotNil(t, committed.Open)
	require.False(t, *committed.Open)
}

func TestThinkingWithoutOverrideKeepsNilAfterCommit(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Thinking(0, "hm")
	require.Nil(t, feed.Blocks()[0].(*transcript.Thinking).Open)

	feed.Commit(reply(thinkingPart("hm")))
	committed := feed.Blocks()[0].(*transcript.Thinking)
	require.Nil(t, committed.Open)
}

func TestThinkingOverridesAndDurationsFollowCommitOrder(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Thinking(0, "first")
	first := feed.Blocks()[0].(*transcript.Thinking)
	first.Toggle(transcript.Context{}) // expanded override
	first.Started = time.Now().Add(-2 * time.Second)

	feed.Thinking(1, "second") // freezes first.Took at ~2s
	second := feed.Blocks()[1].(*transcript.Thinking)
	second.Open = boolp(false) // explicit collapsed override
	second.Started = time.Now().Add(-5 * time.Second)
	feed.Text(2, "done")

	feed.Commit(reply(thinkingPart("first"), thinkingPart("second"), llm.Part{Kind: llm.PartText, Text: "done"}))
	blocks := feed.Blocks()
	require.Len(t, blocks, 3)

	one := blocks[0].(*transcript.Thinking)
	two := blocks[1].(*transcript.Thinking)
	require.Equal(t, "first", one.Text)
	require.Equal(t, "second", two.Text)
	require.NotNil(t, one.Open)
	require.True(t, *one.Open)
	require.NotNil(t, two.Open)
	require.False(t, *two.Open)
	require.GreaterOrEqual(t, one.Took, 2*time.Second)
	require.Less(t, one.Took, 4*time.Second)
	require.GreaterOrEqual(t, two.Took, 5*time.Second)
	require.Equal(t, "done", blocks[2].(*transcript.Prose).Text)
}

func TestThinkingOverrideWithoutCommittedCounterpartIsDiscarded(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Thinking(0, "hm")
	feed.Blocks()[0].(*transcript.Thinking).Open = boolp(true)

	feed.Commit(reply(llm.Part{Kind: llm.PartText, Text: "done"}))
	blocks := feed.Blocks()
	require.Len(t, blocks, 1)
	require.Equal(t, "done", blocks[0].(*transcript.Prose).Text)
}
