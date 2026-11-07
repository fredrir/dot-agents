package bench_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/tests/fakes"
)

const benchKernelTeam = "bench-team"

// benchKernel is a started kernel with one attached root and a fake runtime.
type benchKernel struct {
	kernel *kernel.Kernel
	store  *store.Store
	fake   *fakes.Runtime
	root   kernel.Caller
}

func benchNewKernel(b *testing.B) *benchKernel {
	b.Helper()
	dir := b.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	fake := fakes.NewRuntime()
	k := kernel.New(kernel.Options{
		Team: benchKernelTeam, Cwd: dir, Socket: filepath.Join(dir, "k.sock"), Store: db,
		Layout:    paths.Layout{Home: dir},
		RootToken: "bench-root-token", SettingsJSON: []byte(`{"concurrency": 8, "maxDepth": 3}`),
		BridgeEntry: "/bridge/index.ts",
		NewRuntime:  func(kernel.Launcher) runtime.Runtime { return fake },
	})
	if err := k.Start(context.Background()); err != nil {
		b.Fatal(err)
	}
	attached, err := k.Attach(context.Background(), kernel.AttachRequest{
		Cwd: dir, Model: "bench/model", Thinking: "max", Root: true, RootToken: "bench-root-token",
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		k.Shutdown(context.Background())
		_ = db.Close()
	})
	return &benchKernel{kernel: k, store: db, fake: fake, root: attached.Caller}
}

func (h *benchKernel) spawn(b *testing.B, name string) *fakes.Process {
	b.Helper()
	encoded, err := json.Marshal(map[string]string{"name": name, "description": "bench", "prompt": "work"})
	if err != nil {
		b.Fatal(err)
	}
	result, err := h.kernel.CallTool(context.Background(), kernel.ToolCall{
		Caller: h.root, CallID: "spawn", Name: "subagent", Arguments: encoded,
	})
	if err != nil || result.IsError {
		b.Fatalf("spawn: %v %+v", err, result)
	}
	select {
	case process := <-h.fake.Started:
		return process
	case <-time.After(5 * time.Second):
		b.Fatal("no process started")
		return nil
	}
}

func (h *benchKernel) waitToolCalls(b *testing.B, id string, want int64) {
	b.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		row, err := h.store.Q().GetAgent(context.Background(), id)
		if err == nil && row.ToolCalls == want && row.CurrentTool == "" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	row, _ := h.store.Q().GetAgent(context.Background(), id)
	b.Fatalf("tool calls never reached %d (got %d, current tool %q)", want, row.ToolCalls, row.CurrentTool)
}

// benchSeedAgents inserts n children under the team's root without starting processes.
func benchSeedAgents(b *testing.B, db *store.Store, n int) {
	b.Helper()
	ctx := context.Background()
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		root, err := q.GetAgentByPath(ctx, storedb.GetAgentByPathParams{TeamID: benchKernelTeam, Path: ""})
		if err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("worker-%03d", i)
			if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
				ID: fmt.Sprintf("bench-%04d", i), TeamID: benchKernelTeam, ParentID: sql.NullString{String: root.ID, Valid: true},
				Name: name, Path: name, Description: "bench child", Depth: 1,
				Mode: "normal", Status: "idle", Cwd: "/work", Now: int64(i + 1),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
}

// BenchmarkKernelSnapshot100Agents measures the TUI's full-state read path.
func BenchmarkKernelSnapshot100Agents(b *testing.B) {
	h := benchNewKernel(b)
	benchSeedAgents(b, h.store, 100)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		views, err := h.kernel.Snapshot(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(views) != 101 {
			b.Fatalf("got %d views", len(views))
		}
	}
}

// BenchmarkKernelToolEvents drives 10k tool start/end events through one child
// and measures the time until the final state is durable.
func BenchmarkKernelToolEvents(b *testing.B) {
	h := benchNewKernel(b)
	process := h.spawn(b, "worker")
	const events = 10_000
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		id := process.Spec.AgentID
		process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
		b.StartTimer()
		for e := 0; e < events; e++ {
			callID := fmt.Sprintf("call-%d", e)
			process.Emit(runtime.Event{Kind: runtime.EventToolStarted, ToolCallID: callID, ToolName: "bash", ToolLabel: "bash go test"})
			process.Emit(runtime.Event{Kind: runtime.EventToolEnded, ToolCallID: callID})
		}
		process.Emit(
			runtime.Event{Kind: runtime.EventAssistant, Text: "done", StopReason: "stop"},
			runtime.Event{Kind: runtime.EventSettled},
		)
		b.StopTimer()
		h.waitToolCalls(b, id, int64((i+1)*events))
		b.StartTimer()
	}
}

// BenchmarkKernelInbox measures enqueue + pull + ack for one message batch.
func BenchmarkKernelInbox(b *testing.B) {
	h := benchNewKernel(b)
	const batch = 50
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		seq := int64(0)
		for m := 0; m < batch; m++ {
			if err := h.kernel.SendUserMessage(ctx, h.root, "lead", fmt.Sprintf("message %d %d", i, m)); err != nil {
				b.Fatal(err)
			}
		}
		b.StartTimer()
		messages, err := h.kernel.PullInbox(ctx, h.root)
		if err != nil {
			b.Fatal(err)
		}
		if len(messages) != batch {
			b.Fatalf("got %d messages", len(messages))
		}
		seqs := make([]int64, 0, batch)
		for _, message := range messages {
			seqs = append(seqs, message.Seq)
			seq = message.Seq
		}
		if err := h.kernel.AckInbox(ctx, h.root, seqs); err != nil {
			b.Fatal(err)
		}
		_ = seq
	}
}

// BenchmarkKernelSettle measures one run-start + settle transition.
func BenchmarkKernelSettle(b *testing.B) {
	h := benchNewKernel(b)
	process := h.spawn(b, "worker")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		process.Emit(
			runtime.Event{Kind: runtime.EventRunStarted},
			runtime.Event{Kind: runtime.EventAssistant, Text: "done", StopReason: "stop"},
			runtime.Event{Kind: runtime.EventSettled},
		)
		b.StartTimer()
		// Measure the event-to-durable latency, including the single
		// transaction that now covers turn end, status and journal.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			row, err := h.store.Q().GetAgent(context.Background(), process.Spec.AgentID)
			if err == nil && row.Turns == int64(i+1) && domain.Status(row.Status) == domain.StatusIdle {
				break
			}
			time.Sleep(100 * time.Microsecond)
		}
		b.StopTimer()
	}
}
