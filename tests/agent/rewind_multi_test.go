package agent_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

// assertToolExchangesComplete checks that every tool call has a result and every
// tool result belongs to a call still present in the transcript.
func assertToolExchangesComplete(t *testing.T, messages []llm.Message) {
	t.Helper()
	pending := map[string]bool{}
	for _, message := range messages {
		for _, part := range message.Parts {
			if part.Kind == llm.PartToolCall {
				pending[part.ID] = true
			}
		}
	}
	for _, message := range messages {
		for _, part := range message.Parts {
			if part.Kind != llm.PartToolResult {
				continue
			}
			require.True(t, pending[part.ID], "tool result %q has no matching call", part.ID)
			delete(pending, part.ID)
		}
	}
	require.Empty(t, pending, "tool calls without results")
}

func TestRewindMultiCallReplyUndoesEveryActionInTheReply(t *testing.T) {
	for _, index := range []int{0, 1} {
		t.Run(fmt.Sprintf("checkpoint-%d", index), func(t *testing.T) {
			dir := t.TempDir()
			a := writeTestFile(t, dir, "a.txt", "hello\n")
			b := writeTestFile(t, dir, "b.txt", "world\n")
			r := newSafety(t, safetyArgs{
				dir: dir, truncate: true, steps: []step{
					{calls: []llm.Part{
						call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"first"}`),
						call("c2", "edit", `{"path":"b.txt","old_string":"world","new_string":"second"}`),
					}},
					{text: "done"},
				},
			})
			r.submit("change both")
			r.settled(t, 1)
			require.Equal(t, "first\n", readTestFile(t, a))
			require.Equal(t, "second\n", readTestFile(t, b))

			checkpoints := r.agent.Checkpoints()
			require.Len(t, checkpoints, 2)
			require.Equal(t, 1, checkpoints[0].MessageIndex)
			require.Equal(t, checkpoints[0].MessageIndex, checkpoints[1].MessageIndex,
				"calls from one reply share the reply boundary")
			require.Len(t, r.agent.Messages(), 5)
			assertToolExchangesComplete(t, r.agent.Messages())

			result, err := r.agent.Rewind(index)
			require.NoError(t, err)
			require.Equal(t, index, result.Index)
			require.Equal(t, 2, result.Checkpoints, "the selected action and its earlier sibling rewind together")
			require.Equal(t, 1, result.Messages)
			require.True(t, result.TranscriptTruncated)
			require.Equal(t, int64(1), result.TranscriptSeq)
			require.ElementsMatch(t, []string{a, b}, result.Restored, "both files changed by the reply are restored")
			require.Equal(t, "hello\n", readTestFile(t, a))
			require.Equal(t, "world\n", readTestFile(t, b))
			require.Empty(t, r.agent.Checkpoints())
			require.Len(t, r.agent.Messages(), 1)
			require.Equal(t, "change both", r.agent.Messages()[0].Text())
			assertToolExchangesComplete(t, r.agent.Messages())

			calls := r.trunc.calls()
			require.Len(t, calls, 1)
			require.Equal(t, int64(1), calls[0].afterSeq)
		})
	}
}

func TestRewindMultiCallRepliesPerReplyAndPerConversationBoundary(t *testing.T) {
	for _, index := range []int{2, 3} {
		t.Run(fmt.Sprintf("checkpoint-%d", index), func(t *testing.T) {
			dir := t.TempDir()
			a := writeTestFile(t, dir, "a.txt", "hello\n")
			b := writeTestFile(t, dir, "b.txt", "world\n")
			r := newSafety(t, safetyArgs{
				dir: dir, steps: []step{
					{calls: []llm.Part{
						call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"one"}`),
						call("c2", "edit", `{"path":"b.txt","old_string":"world","new_string":"one"}`),
					}},
					{text: "first"},
					{calls: []llm.Part{
						call("c3", "edit", `{"path":"a.txt","old_string":"one","new_string":"two"}`),
						call("c4", "edit", `{"path":"b.txt","old_string":"one","new_string":"two"}`),
					}},
					{text: "second"},
				},
			})
			r.submit("first change")
			r.settled(t, 1)
			r.submit("second change")
			r.settled(t, 2)
			require.Equal(t, "two\n", readTestFile(t, a))
			require.Equal(t, "two\n", readTestFile(t, b))

			checkpoints := r.agent.Checkpoints()
			require.Len(t, checkpoints, 4)
			require.Equal(t, []int{1, 1, 6, 6}, []int{
				checkpoints[0].MessageIndex, checkpoints[1].MessageIndex,
				checkpoints[2].MessageIndex, checkpoints[3].MessageIndex,
			})
			require.Equal(t, []int{0, 5, 10}, r.agent.ConversationTargets(),
				"human turns stay safe boundaries around multi-call replies")
			require.Len(t, r.agent.Messages(), 10)

			result, err := r.agent.Rewind(index)
			require.NoError(t, err)
			require.Equal(t, 2, result.Checkpoints)
			require.Equal(t, 6, result.Messages, "the second user turn stays, its reply and results go")
			require.ElementsMatch(t, []string{a, b}, result.Restored)
			require.Equal(t, "one\n", readTestFile(t, a), "files keep the first reply's changes")
			require.Equal(t, "one\n", readTestFile(t, b))
			require.Len(t, r.agent.Checkpoints(), 2)
			messages := r.agent.Messages()
			require.Equal(t, "first", messages[4].Text())
			require.Equal(t, "second change", messages[5].Text())
			assertToolExchangesComplete(t, messages)

			result, err = r.agent.Rewind(1)
			require.NoError(t, err)
			require.Equal(t, 2, result.Checkpoints)
			require.Equal(t, 1, result.Messages)
			require.Equal(t, "hello\n", readTestFile(t, a))
			require.Equal(t, "world\n", readTestFile(t, b))
			require.Empty(t, r.agent.Checkpoints())
			assertToolExchangesComplete(t, r.agent.Messages())
		})
	}
}

func TestRewindKeepsIrreversibleCheckpointBetweenReplies(t *testing.T) {
	dir := t.TempDir()
	a := writeTestFile(t, dir, "a.txt", "hello\n")
	b := writeTestFile(t, dir, "b.txt", "world\n")
	r := newSafety(t, safetyArgs{
		dir: dir, mode: agent.ModeAuto, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"first"}`)}},
			{text: "first"},
			{calls: []llm.Part{call("c2", "bash", `{"command":"printf x >> b.txt"}`)}},
			{text: "bash"},
			{calls: []llm.Part{call("c3", "edit", `{"path":"b.txt","old_string":"world\nx","new_string":"second"}`)}},
			{text: "second"},
		},
	})
	for i, text := range []string{"first change", "run bash", "second change"} {
		r.submit(text)
		r.settled(t, i+1)
	}
	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 3)
	require.True(t, checkpoints[1].Unreversible)
	require.Equal(t, "first\n", readTestFile(t, a))
	require.Equal(t, "second", readTestFile(t, b))

	// Rewinding to the first edit undoes the bash call and the later edit. The
	// bash itself stays with a warning because its effects cannot be restored.
	result, err := r.agent.Rewind(0)
	require.NoError(t, err)
	require.Equal(t, 2, result.Checkpoints)
	require.Equal(t, 5, result.Messages)
	require.ElementsMatch(t, []string{b}, result.Restored)
	require.Contains(t, result.Skipped, "bash: printf x >> b.txt")
	require.Equal(t, "first\n", readTestFile(t, a), "the earlier edit is outside this rewind")
	require.Equal(t, "world\nx", readTestFile(t, b), "the bash effect remains")
	require.Len(t, r.agent.Checkpoints(), 1)
	require.Equal(t, "run bash", r.agent.Messages()[4].Text(),
		"the transcript stops before the reply that ran bash")
	assertToolExchangesComplete(t, r.agent.Messages())

	result, err = r.agent.Rewind(-1)
	require.NoError(t, err)
	require.Equal(t, "hello\n", readTestFile(t, a))
	require.Empty(t, r.agent.Checkpoints())
	assertToolExchangesComplete(t, r.agent.Messages())
}

func TestRewindMultiCallReplyWithIrreversibleActionUndoesSelectedSibling(t *testing.T) {
	dir := t.TempDir()
	a := writeTestFile(t, dir, "a.txt", "hello\n")
	b := writeTestFile(t, dir, "b.txt", "world\n")
	r := newSafety(t, safetyArgs{
		dir: dir, mode: agent.ModeAuto, steps: []step{
			{calls: []llm.Part{
				call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"first"}`),
				call("c2", "bash", `{"command":"printf x >> b.txt"}`),
				call("c3", "edit", `{"path":"b.txt","old_string":"world\nx","new_string":"second"}`),
			}},
			{text: "done"},
		},
	})
	r.submit("change everything")
	r.settled(t, 1)
	require.Equal(t, "first\n", readTestFile(t, a))
	require.Equal(t, "second", readTestFile(t, b))
	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 3)
	require.Equal(t, checkpoints[0].MessageIndex, checkpoints[2].MessageIndex)

	// c3 is the newest checkpoint, but it shares a reply with c1 and c2. The
	// whole reply rewinds: c3 and c1 are restored, c2 is skipped with a warning.
	result, err := r.agent.Rewind(2)
	require.NoError(t, err)
	require.Equal(t, 3, result.Checkpoints)
	require.Equal(t, 1, result.Messages)
	require.ElementsMatch(t, []string{a, b}, result.Restored)
	require.Contains(t, result.Skipped, "bash: printf x >> b.txt")
	require.Equal(t, "hello\n", readTestFile(t, a))
	require.Equal(t, "world\nx", readTestFile(t, b), "the irreversible bash effect remains")
	require.Empty(t, r.agent.Checkpoints())
	assertToolExchangesComplete(t, r.agent.Messages())
}

func TestRewindNewestSingleActionCheckpointIsNoop(t *testing.T) {
	dir := t.TempDir()
	a := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, truncate: true, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)
	require.Len(t, r.agent.Checkpoints(), 1)

	result, err := r.agent.Rewind(0)
	require.NoError(t, err)
	require.Zero(t, result.Checkpoints)
	require.Equal(t, 4, result.Messages)
	require.False(t, result.TranscriptTruncated)
	require.Equal(t, "bye\n", readTestFile(t, a))
	require.Len(t, r.agent.Checkpoints(), 1)
	require.Empty(t, r.trunc.calls())
	assertToolExchangesComplete(t, r.agent.Messages())

	result, err = r.agent.Rewind(-1)
	require.NoError(t, err)
	require.Equal(t, 1, result.Checkpoints)
	require.Equal(t, "hello\n", readTestFile(t, a))
	require.Empty(t, r.agent.Checkpoints())
	assertToolExchangesComplete(t, r.agent.Messages())
}

func TestRewindSingleActionCheckpointRemainsAKeepPoint(t *testing.T) {
	dir := t.TempDir()
	a := writeTestFile(t, dir, "a.txt", "hello\n")
	b := writeTestFile(t, dir, "b.txt", "world\n")
	r := newSafety(t, safetyArgs{
		dir: dir, truncate: true, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"one"}`)}},
			{text: "first"},
			{calls: []llm.Part{call("c2", "edit", `{"path":"b.txt","old_string":"world","new_string":"two"}`)}},
			{text: "second"},
		},
	})
	r.submit("first change")
	r.settled(t, 1)
	r.submit("second change")
	r.settled(t, 2)
	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 2)
	require.NotEqual(t, checkpoints[0].MessageIndex, checkpoints[1].MessageIndex)
	require.Len(t, r.agent.Messages(), 8)

	// c1 is the only action in its reply, so it stays as the rewind point and
	// only the later reply is undone.
	result, err := r.agent.Rewind(0)
	require.NoError(t, err)
	require.Equal(t, 1, result.Checkpoints)
	require.Equal(t, 5, result.Messages)
	require.Equal(t, []string{b}, result.Restored)
	require.Equal(t, "one\n", readTestFile(t, a))
	require.Equal(t, "world\n", readTestFile(t, b))
	require.Len(t, r.agent.Checkpoints(), 1)
	messages := r.agent.Messages()
	require.Equal(t, "first", messages[3].Text())
	require.Equal(t, "second change", messages[4].Text())
	assertToolExchangesComplete(t, messages)
}

func TestRewindConversationOnlyLeavesMultiCallCheckpointsAlone(t *testing.T) {
	dir := t.TempDir()
	a := writeTestFile(t, dir, "a.txt", "hello\n")
	b := writeTestFile(t, dir, "b.txt", "world\n")
	r := newSafety(t, safetyArgs{
		dir: dir, truncate: true, steps: []step{
			{calls: []llm.Part{
				call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"first"}`),
				call("c2", "edit", `{"path":"b.txt","old_string":"world","new_string":"second"}`),
			}},
			{text: "done"},
		},
	})
	r.submit("change both")
	r.settled(t, 1)
	require.Equal(t, []int{0, 5}, r.agent.ConversationTargets())

	result, err := r.agent.RewindConversation(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, -1, result.Index)
	require.Zero(t, result.Checkpoints)
	require.Zero(t, result.Messages)
	require.True(t, result.TranscriptTruncated)
	require.Equal(t, int64(0), result.TranscriptSeq)
	require.Empty(t, r.agent.Messages())
	require.Len(t, r.agent.Checkpoints(), 2, "conversation-only rewind keeps checkpoints")
	require.Equal(t, "first\n", readTestFile(t, a))
	require.Equal(t, "second\n", readTestFile(t, b))
}
