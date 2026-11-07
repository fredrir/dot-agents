package kernel_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/tests/fakes"
)

func toolStarted(id, label string) runtime.Event {
	return runtime.Event{Kind: runtime.EventToolStarted, ToolCallID: id, ToolName: "bash", ToolLabel: label}
}

func toolEnded(id string) runtime.Event {
	return runtime.Event{Kind: runtime.EventToolEnded, ToolCallID: id}
}

// requireAgent waits for an agent row to satisfy pred and returns it.
func requireAgent(t *testing.T, h *harness, id string, pred func(storedb.Agent) bool, msg string) storedb.Agent {
	t.Helper()
	var row storedb.Agent
	require.Eventually(t, func() bool {
		got, err := h.db.Q().GetAgent(context.Background(), id)
		if err != nil {
			return false
		}
		row = got
		return pred(got)
	}, waitFor, tick, msg)
	return row
}

// TestToolStatusCoalescesButCountsExactly drives a burst of tool events and
// verifies the coalesced writer keeps tool_calls exact and clears the label.
func TestToolStatusCoalescesButCountsExactly(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	id := process.Spec.AgentID

	const events = 200
	process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	for i := 0; i < events; i++ {
		call := fmt.Sprintf("call-%d", i)
		process.Emit(toolStarted(call, "bash event"), toolEnded(call))
	}
	process.Emit(
		runtime.Event{Kind: runtime.EventAssistant, Text: "done", StopReason: "stop"},
		runtime.Event{Kind: runtime.EventSettled},
	)

	row := requireAgent(t, h, id, func(row storedb.Agent) bool {
		return domain.Status(row.Status) == domain.StatusIdle && row.CurrentTool == ""
	}, "agent settled")
	require.Equal(t, int64(events), row.ToolCalls, "every started tool is counted even when labels coalesce")
	require.Equal(t, int64(1), row.Turns)
}

// TestCurrentToolTracksLastActiveTool checks the coalesced label is the top of
// the active-tool stack and is persisted shortly after the burst.
func TestCurrentToolTracksLastActiveTool(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	id := process.Spec.AgentID

	process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	process.Emit(toolStarted("a", "bash first"), toolStarted("b", "read second"))
	requireAgent(t, h, id, func(row storedb.Agent) bool {
		return row.CurrentTool == "read second" && row.ToolCalls == 2
	}, "the latest tool label is flushed")

	process.Emit(toolEnded("b"))
	requireAgent(t, h, id, func(row storedb.Agent) bool {
		return row.CurrentTool == "bash first"
	}, "ending the newest tool reveals the previous one")

	process.Emit(toolEnded("a"))
	requireAgent(t, h, id, func(row storedb.Agent) bool {
		return row.CurrentTool == ""
	}, "ending the last tool clears the label")

	process.Finish("done")
	row := requireAgent(t, h, id, func(row storedb.Agent) bool {
		return domain.Status(row.Status) == domain.StatusIdle
	}, "agent settled")
	require.Empty(t, row.CurrentTool, "settle always clears current_tool")
}

// TestSettleAppliesPendingToolDelta checks a settle that arrives in the same
// burst as tool events still folds the coalesced delta into the turn tx.
func TestSettleAppliesPendingToolDelta(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	id := process.Spec.AgentID

	process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	process.Emit(toolStarted("a", "bash"), toolEnded("a"), toolStarted("b", "read"))
	process.Emit(runtime.Event{Kind: runtime.EventSettled})

	row := requireAgent(t, h, id, func(row storedb.Agent) bool {
		return domain.Status(row.Status) == domain.StatusIdle
	}, "agent settled")
	require.Equal(t, int64(2), row.ToolCalls)
	require.Empty(t, row.CurrentTool)
}

// TestShutdownFlushesPendingToolStatus ensures kernel shutdown persists an
// update that is still inside the debounce window.
func TestShutdownFlushesPendingToolStatus(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	id := process.Spec.AgentID
	process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	process.Emit(toolStarted("a", "bash running"))

	h.kernel.Shutdown(context.Background())
	row, err := h.db.Q().GetAgent(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, domain.StatusStopped, domain.Status(row.Status))
	require.Empty(t, row.CurrentTool, "an exited process has no current tool")
	require.Equal(t, int64(1), row.ToolCalls, "the pending increment survives shutdown")
}

// TestSettlePublishesFinalState guards the flush/settle ordering: a stale
// running snapshot published by a racing flush must never follow the settled
// event.
func TestSettlePublishesFinalState(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	id := process.Spec.AgentID
	sub := h.kernel.Subscribe(func(event kernel.Event) bool {
		return event.Kind == kernel.EventAgent && event.AgentID == id
	})
	defer sub.Close()

	for i := 0; i < 20; i++ {
		process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
		process.Emit(toolStarted("a", "bash running"))
		process.Emit(runtime.Event{Kind: runtime.EventSettled})
	}
	requireAgent(t, h, id, func(row storedb.Agent) bool {
		return domain.Status(row.Status) == domain.StatusIdle && row.Turns == 20
	}, "all turns settled")
	// Give a stale flush publish time to arrive, then drain what the bus holds.
	time.Sleep(250 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var statuses []domain.Status
	tools := []string{}
	for {
		event, err := sub.Next(ctx)
		if err != nil {
			break
		}
		statuses = append(statuses, event.Agent.Status)
		tools = append(tools, event.Agent.CurrentTool)
	}
	require.NotEmpty(t, statuses)
	require.Equal(t, domain.StatusIdle, statuses[len(statuses)-1], "last published state is settled")
	require.Empty(t, tools[len(tools)-1], "last published state has no current tool")
}

// TestJournalKeepsAuditOrder checks the combined inbox/settle transactions keep
// journal rows in causal order.
func TestJournalKeepsAuditOrder(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	id := process.Spec.AgentID
	require.NoError(t, h.kernel.SendUserMessage(context.Background(), h.root, "worker", "one more thing"))
	process.Finish("done")
	require.Eventually(t, func() bool { return h.status("worker") == domain.StatusIdle }, waitFor, tick)

	rows, err := h.db.Q().ListJournal(context.Background(), id)
	require.NoError(t, err)
	kinds := make([]string, 0, len(rows))
	for _, row := range rows {
		kinds = append(kinds, row.Kind)
	}
	require.Contains(t, kinds, "spawned")
	require.Contains(t, kinds, "inbox")
	require.Contains(t, kinds, "settled")
	spawned, inbox, settled := indexOf(kinds, "spawned"), indexOf(kinds, "inbox"), indexOf(kinds, "settled")
	require.Less(t, spawned, inbox, "the spawn task is queued before the child settles")
	require.Less(t, inbox, settled, "settle is journaled after its input")
}

func indexOf(values []string, want string) int {
	for i, value := range values {
		if value == want {
			return i
		}
	}
	return -1
}

// TestToolEventsFromParallelChildren confirms the shared writer keeps every
// agent's counter independent.
func TestToolEventsFromParallelChildren(t *testing.T) {
	h := newHarness(t)
	first := h.spawn("one")
	second := h.spawn("two")
	const events = 50
	var wg sync.WaitGroup
	for _, process := range []*fakes.Process{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
			for i := 0; i < events; i++ {
				process.Emit(toolStarted("call", "bash"), toolEnded("call"))
			}
			process.Emit(runtime.Event{Kind: runtime.EventSettled})
		}()
	}
	wg.Wait()
	for _, process := range []*fakes.Process{first, second} {
		id := process.Spec.AgentID
		row := requireAgent(t, h, id, func(row storedb.Agent) bool {
			return domain.Status(row.Status) == domain.StatusIdle
		}, "parallel child settled")
		require.Equal(t, int64(events), row.ToolCalls)
		require.Empty(t, row.CurrentTool)
	}
}

// TestPullInboxResolvesSenderAddress checks the joined pull returns the root's
// address and keeps missing senders empty without a per-message lookup.
func TestPullInboxResolvesSenderAddress(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("worker")
	caller := process.Caller(t)
	require.NoError(t, h.kernel.SendUserMessage(context.Background(), h.root, "worker", "hello"))
	messages := h.eventuallyInbox(caller)
	require.Len(t, messages, 1)
	require.Equal(t, "lead", messages[0].Sender)
	require.Equal(t, []string{"hello"}, messages[0].Parts)
}
