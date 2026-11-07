package kernel_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func attachedToolNames(result kernel.AttachResult) []string {
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// TestLeafAttachOmitsDelegationTools checks that a child at the depth limit is
// not offered an action the kernel would reject, and that its prompt stops
// advertising delegation.
func TestLeafAttachOmitsDelegationTools(t *testing.T) {
	h := newHarness(t)
	leaf := h.spawn("scout").Caller(t)
	attached, err := h.kernel.Attach(context.Background(), kernel.AttachRequest{Caller: leaf})
	require.NoError(t, err)

	tools := attachedToolNames(attached)
	require.NotContains(t, tools, protocol.ToolSubagent)
	require.NotContains(t, tools, protocol.ToolSubagentFork)
	require.Contains(t, tools, protocol.ToolSendMessage, "a leaf can still report to its parent")
	require.Contains(t, tools, protocol.ToolTaskList, "the team task board stays available")
	require.NotContains(t, attached.SystemPrompt, "Start independent delegations")
	require.Contains(t, attached.SystemPrompt, "A shared task board is available in this session.")

	require.Contains(t, attachedToolNames(h.rootAttach), protocol.ToolSubagent, "the root keeps the delegation tools")
	require.Contains(t, h.rootAttach.SystemPrompt, "Start independent delegations")
}

// TestResponderAttachOffersOnlyAnswerDialog keeps a dialog responder minimal:
// every other tool is rejected by the kernel, so it is not offered.
func TestResponderAttachOffersOnlyAnswerDialog(t *testing.T) {
	h := newHarness(t)
	h.blockedChild(confirmDialog())
	fork := h.fake.Next(t)
	responder := fork.Responder(t)
	attached, err := h.kernel.Attach(context.Background(), kernel.AttachRequest{Caller: responder})
	require.NoError(t, err)
	require.Equal(t, []string{protocol.ToolAnswerDialog}, attachedToolNames(attached))
	require.NotContains(t, attached.SystemPrompt, "Start independent delegations")
}

// TestSettlementNoticeCapsLargeClosingMessage is the 51 KiB regression: the
// parent gets a short notice with a spill path, never the whole message.
func TestSettlementNoticeCapsLargeClosingMessage(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	closing := strings.Repeat("closing line\n", (51<<10)/13)
	process.Finish(closing)

	messages := h.eventuallyInbox(h.root)
	require.Equal(t, "notice", messages[0].Kind)
	parts := messages[0].Parts
	require.Equal(t, "Its closing message:", parts[1])
	notice := parts[2]
	require.NotContains(t, notice, closing, "the closing message is not delivered verbatim")
	require.LessOrEqual(t, len(notice), 4<<10+256, "notice stays near the 4 KiB cap")
	require.Contains(t, notice, "full output: ")

	path := spillPath(t, notice)
	full, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, len(closing), len(string(full)), "the spill file keeps the whole closing message")

	journal := journalData(t, h, process.Spec.AgentID)
	settled := requireKind(t, journal, "settled")
	require.InDelta(t, 4<<10, settled["closingBytes"], 512)
	require.Equal(t, true, settled["closingTruncated"])
	require.Equal(t, float64(3), settled["noticeParts"])
	require.Equal(t, true, settled["notified"])

	requireKind(t, journal, "run_started")
	// The inbox audit row belongs to the recipient, not the child.
	inbox := requireKind(t, journalData(t, h, h.root.AgentID), "inbox")
	require.Positive(t, inbox["bytes"])
	require.Equal(t, float64(3), inbox["parts"])
}

// TestCrashNoticeCapsLargeDiagnostic covers a crash whose stderr would
// otherwise flood the parent.
func TestCrashNoticeCapsLargeDiagnostic(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	process.Crash(nil, strings.Repeat("stack frame\n", 6000))

	messages := h.eventuallyInbox(h.root)
	parts := messages[0].Parts
	require.Equal(t, "Background subagent scout failed before it finished.", parts[0])
	require.Equal(t, "It left no closing message.", parts[1])
	diagnostic := parts[2]
	require.LessOrEqual(t, len(diagnostic), 4<<10+256)
	require.Contains(t, diagnostic, "full output: ")
	require.FileExists(t, spillPath(t, diagnostic))

	journal := journalData(t, h, process.Spec.AgentID)
	exited := requireKind(t, journal, "process_exited")
	require.Equal(t, true, exited["truncated"])
	detail, _ := exited["detail"].(string)
	require.LessOrEqual(t, len(detail), 4<<10+256)
}

// TestCompletedChildThatMessagedParentSkipsSettlement is the duplicate-notice
// case: the parent already got the result, so no second settlement arrives.
func TestCompletedChildThatMessagedParentSkipsSettlement(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Emit(
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{
			Kind: runtime.EventToolStarted, ToolCallID: "m1", ToolName: protocol.ToolSendMessage,
			ToolLabel: "Send message", ToolArgs: map[string]any{"agent": "lead"},
		},
		runtime.Event{Kind: runtime.EventToolEnded, ToolCallID: "m1"},
		runtime.Event{Kind: runtime.EventAssistant, Text: "finished the review", StopReason: "stop"},
		runtime.Event{Kind: runtime.EventSettled},
	)
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusIdle }, waitFor, tick)
	require.Empty(t, h.inbox(h.root), "a completed child that already messaged its parent settles silently")
}

// TestFailedChildStillSettlesAfterMessagingParent keeps the suppression narrow:
// a failure needs its own notice even when the child's last action was a
// message.
func TestFailedChildStillSettlesAfterMessagingParent(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Emit(
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{
			Kind: runtime.EventToolStarted, ToolCallID: "m1", ToolName: protocol.ToolSendMessage,
			ToolLabel: "Send message", ToolArgs: map[string]any{"agent": "lead"},
		},
		runtime.Event{Kind: runtime.EventToolEnded, ToolCallID: "m1"},
		runtime.Event{
			Kind: runtime.EventAssistant, Text: "partial", StopReason: "error",
			ErrorMessage: "provider failed: " + strings.Repeat("stack line\n", 4000),
		},
		runtime.Event{Kind: runtime.EventSettled},
	)
	messages := h.eventuallyInbox(h.root)
	require.Equal(t, "Background subagent scout failed before it finished.", messages[0].Parts[0])
	diagnostic := messages[0].Parts[len(messages[0].Parts)-1]
	require.Contains(t, diagnostic, "provider failed")
	require.LessOrEqual(t, len(diagnostic), 4<<10+256, "the failure diagnostic is capped too")
	require.Contains(t, diagnostic, "full output: ")

	settled := requireKind(t, journalData(t, h, process.Spec.AgentID), "settled")
	require.Equal(t, true, settled["diagnosticTruncated"])
	require.Equal(t, true, settled["notified"])
}

// TestInterruptedWaitRestartNoticeDoesNotStartATurn distinguishes a wait that
// the restart interrupted (nothing was in flight) from a running turn.
func TestInterruptedWaitRestartNoticeDoesNotStartATurn(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Emit(
		runtime.Event{Kind: runtime.EventSession, SessionFile: childSession},
		runtime.Event{Kind: runtime.EventRunStarted},
	)
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	epoch, err := strconv.ParseInt(process.Env(kernel.EnvEpoch), 10, 64)
	require.NoError(t, err)
	_, err = h.db.Q().InsertWait(context.Background(), storedb.InsertWaitParams{
		AgentID: process.Spec.AgentID, LeaseEpoch: epoch, CallID: "wait-call",
		Deadline: time.Now().Add(time.Hour).UnixMilli(), Now: time.Now().UnixMilli(),
	})
	require.NoError(t, err)
	h.kernel.Shutdown(context.Background())

	h.boot()
	require.Never(t, func() bool { return len(h.fake.Started) > 0 }, 200*time.Millisecond, 10*time.Millisecond,
		"a wait-only restart must not spend a process and a turn on a notice")

	result := h.call(h.root, "send_message", map[string]string{"agent": "scout", "message": "continue"})
	require.Equal(t, "message delivered to agent scout", result.Text)
	revived := h.fake.Next(t)
	messages := h.inbox(revived.Caller(t))
	require.Len(t, messages, 2)
	require.Equal(t, "notice", messages[0].Kind)
	require.Equal(t,
		[]string{"Your process was restarted after an interruption. Your previous turn did not finish. Your wait_agent call was interrupted by the restart."},
		messages[0].Parts)
	require.Equal(t, "message", messages[1].Kind)
}

func spillPath(t *testing.T, notice string) string {
	t.Helper()
	_, rest, ok := strings.Cut(notice, "full output: ")
	require.True(t, ok, notice)
	path, _, ok := strings.Cut(rest, "]")
	require.True(t, ok, notice)
	return path
}

func journalData(t *testing.T, h *harness, agentID string) []storedb.Journal {
	t.Helper()
	rows, err := h.db.Q().ListJournal(context.Background(), agentID)
	require.NoError(t, err)
	return rows
}

func requireKind(t *testing.T, rows []storedb.Journal, kind string) map[string]any {
	t.Helper()
	for _, row := range rows {
		if row.Kind != kind {
			continue
		}
		var data map[string]any
		require.NoError(t, json.Unmarshal([]byte(row.Data), &data), row.Data)
		return data
	}
	t.Fatalf("journal row %q not found", kind)
	return nil
}
