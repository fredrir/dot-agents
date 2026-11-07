package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/tools"
)

const abortedText = "aborted by the user"

// probeTool is a local tool whose behavior a test scripts.
type probeTool struct {
	name string
	run  func(context.Context, json.RawMessage) tools.Result
}

func (p probeTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: p.name, Description: p.name, Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (p probeTool) Label(json.RawMessage) string { return p.name }

func (p probeTool) Run(ctx context.Context, args json.RawMessage) tools.Result {
	return p.run(ctx, args)
}

// probeTracker records how many probe tools overlap and in which order they ran.
type probeTracker struct {
	mu     sync.Mutex
	active int
	peak   int
	starts []string
	ends   []string
}

func (t *probeTracker) enter(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active++
	t.peak = max(t.peak, t.active)
	t.starts = append(t.starts, name)
}

func (t *probeTracker) leave(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	t.ends = append(t.ends, name)
}

func (t *probeTracker) metrics() (peak int, starts, ends []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.peak, append([]string(nil), t.starts...), append([]string(nil), t.ends...)
}

func (t *probeTracker) sleep(name string, delay time.Duration) tools.Tool {
	return probeTool{name: name, run: func(ctx context.Context, args json.RawMessage) tools.Result {
		t.enter(name)
		defer t.leave(name)
		select {
		case <-time.After(delay):
			return tools.Result{Text: name + " " + string(args), Summary: "ok"}
		case <-ctx.Done():
			return tools.Result{Text: "cancelled " + name, Summary: "aborted", IsError: true}
		}
	}}
}

func (t *probeTracker) fail(name string, delay time.Duration) tools.Tool {
	return probeTool{name: name, run: func(ctx context.Context, _ json.RawMessage) tools.Result {
		t.enter(name)
		defer t.leave(name)
		select {
		case <-time.After(delay):
			return tools.Result{Text: "boom " + name, Summary: "failed", IsError: true}
		case <-ctx.Done():
			return tools.Result{Text: "cancelled " + name, Summary: "aborted", IsError: true}
		}
	}}
}

// block signals started, then waits for the context so a test can abort while a
// worker is still running the call.
func (t *probeTracker) block(name string, started chan<- string) tools.Tool {
	return probeTool{name: name, run: func(ctx context.Context, _ json.RawMessage) tools.Result {
		t.enter(name)
		defer t.leave(name)
		started <- name
		<-ctx.Done()
		return tools.Result{Text: "cancelled while running " + name, Summary: "aborted", IsError: true}
	}}
}

// countingHost records the size of every AppendTranscript batch.
type countingHost struct {
	*host
	mu      sync.Mutex
	batches []int
}

func (h *countingHost) AppendTranscript(ctx context.Context, session string, messages ...llm.Message) error {
	h.mu.Lock()
	h.batches = append(h.batches, len(messages))
	h.mu.Unlock()
	return h.host.AppendTranscript(ctx, session, messages...)
}

func (h *countingHost) appended() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int(nil), h.batches...)
}

type parallelRig struct {
	host     *countingHost
	provider *provider
	events   *recorder
	agent    *agent.Agent
}

func newParallel(t *testing.T, workers int, local []tools.Tool, kernel []agent.KernelTool, steps ...step) *parallelRig {
	t.Helper()
	base := newHost()
	h := &countingHost{host: base}
	r := &parallelRig{host: h, provider: &provider{steps: steps}, events: &recorder{}}
	a, err := agent.New(context.Background(), agent.Options{
		Host: h, Models: catalog{r.provider}, Session: "session", Cwd: t.TempDir(), Root: false,
		Attachment: agent.Attachment{Name: "child", Tools: kernel},
		Tools:      local, Thinking: "high", Observer: r.events.observe, ReadOnlyWorkers: workers,
		Mode: agent.ModeAuto,
	})
	require.NoError(t, err)
	r.agent = a
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})
	return r
}

func (r *parallelRig) submit(text string) {
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", text))
}

func (r *parallelRig) settled(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, ok := r.events.find(agent.EventSettled)
		return ok && !r.agent.Status().Running
	}, waitFor, tick)
}

func (r *parallelRig) results(t *testing.T) []llm.Message {
	t.Helper()
	return toolResultMessages(r.host.transcript("session"))
}

func (r *parallelRig) eventsOf(kind agent.EventKind) []agent.Event {
	r.events.mu.Lock()
	defer r.events.mu.Unlock()
	out := make([]agent.Event, 0, len(r.events.events))
	for _, event := range r.events.events {
		if event.Kind == kind {
			out = append(out, event)
		}
	}
	return out
}

func eventIDs(events []agent.Event) []string {
	out := make([]string, 0, len(events))
	for _, event := range events {
		out = append(out, event.Part.ID)
	}
	return out
}

func resultIDs(results []llm.Message) []string {
	out := make([]string, 0, len(results))
	for _, result := range results {
		out = append(out, result.Parts[0].ID)
	}
	return out
}

func TestReadOnlyBatchRunsConcurrentlyAndKeepsOrder(t *testing.T) {
	tracker := &probeTracker{}
	r := newParallel(t, 0, []tools.Tool{
		tracker.sleep("read", 100*time.Millisecond),
		tracker.sleep("ls", 100*time.Millisecond),
		tracker.sleep("glob", 100*time.Millisecond),
		tracker.sleep("grep", 100*time.Millisecond),
	}, nil,
		step{calls: []llm.Part{
			call("c1", "read", `{"path":"1"}`),
			call("c2", "ls", `{"path":"2"}`),
			call("c3", "glob", `{"pattern":"3"}`),
			call("c4", "grep", `{"pattern":"4"}`),
		}},
		step{text: "done"},
	)
	start := time.Now()
	r.submit("explore")
	r.settled(t)
	elapsed := time.Since(start)
	t.Logf("four 100ms read-only calls settled in %v (sequential baseline is about 400ms)", elapsed)

	require.Less(t, elapsed, 250*time.Millisecond, "four 100ms read-only calls should overlap")
	peak, starts, ends := tracker.metrics()
	require.Equal(t, 4, peak)
	require.ElementsMatch(t, []string{"read", "ls", "glob", "grep"}, starts)
	require.ElementsMatch(t, []string{"read", "ls", "glob", "grep"}, ends)

	results := r.results(t)
	require.Len(t, results, 4)
	require.Equal(t, []string{"c1", "c2", "c3", "c4"}, resultIDs(results))
	require.Equal(t, `read {"path":"1"}`, results[0].Parts[0].Text)
	require.Equal(t, `ls {"path":"2"}`, results[1].Parts[0].Text)
	require.Equal(t, `glob {"pattern":"3"}`, results[2].Parts[0].Text)
	require.Equal(t, `grep {"pattern":"4"}`, results[3].Parts[0].Text)
	for _, result := range results {
		require.False(t, result.Parts[0].IsError)
	}
	require.Equal(t, []int{1, 1, 4, 1}, r.host.appended(), "all tool results commit once, in one batch")

	require.Equal(t, []string{"c1", "c2", "c3", "c4"}, eventIDs(r.eventsOf(agent.EventToolStarted)))
	require.Equal(t, []string{"c1", "c2", "c3", "c4"}, eventIDs(r.eventsOf(agent.EventToolEnded)))

	// The model still sees one tool result per call, in call order.
	messages := r.provider.request(1).Messages
	require.Len(t, messages, 6)
	require.Equal(t, []string{"c1", "c2", "c3", "c4"}, resultIDs(messages[2:]))
}

func TestMixedBatchStaysSequential(t *testing.T) {
	tracker := &probeTracker{}
	r := newParallel(t, 0, []tools.Tool{
		tracker.sleep("read", 80*time.Millisecond),
		tracker.sleep("edit", 10*time.Millisecond),
	}, nil,
		step{calls: []llm.Part{
			call("c1", "read", `{"path":"a"}`),
			call("c2", "edit", `{"path":"b"}`),
		}},
		step{text: "done"},
	)
	r.submit("mixed")
	r.settled(t)

	peak, starts, ends := tracker.metrics()
	require.Equal(t, 1, peak, "a mutating call keeps the whole batch sequential")
	require.Equal(t, []string{"read", "edit"}, starts)
	require.Equal(t, []string{"read", "edit"}, ends)
	require.Equal(t, []string{"c1", "c2"}, resultIDs(r.results(t)))
	require.Equal(t, []int{1, 1, 1, 1, 1}, r.host.appended(), "the sequential path still commits per result")
}

func TestReadOnlyErrorIsAPerCallResult(t *testing.T) {
	tracker := &probeTracker{}
	r := newParallel(t, 0, []tools.Tool{
		tracker.sleep("read", 60*time.Millisecond),
		tracker.fail("ls", 60*time.Millisecond),
		tracker.sleep("glob", 60*time.Millisecond),
	}, nil,
		step{calls: []llm.Part{
			call("c1", "read", `{}`),
			call("c2", "ls", `{}`),
			call("c3", "glob", `{}`),
		}},
		step{text: "done"},
	)
	r.submit("explore")
	r.settled(t)

	results := r.results(t)
	require.Len(t, results, 3)
	require.Equal(t, []string{"c1", "c2", "c3"}, resultIDs(results))
	require.False(t, results[0].Parts[0].IsError)
	require.True(t, results[1].Parts[0].IsError)
	require.Contains(t, results[1].Parts[0].Text, "boom")
	require.False(t, results[2].Parts[0].IsError)
	peak, _, _ := tracker.metrics()
	require.Equal(t, 3, peak, "one failing tool does not stop the others")
	settled, _ := r.events.find(agent.EventSettled)
	require.False(t, settled.Aborted, "a tool error does not abort the turn")
	require.Equal(t, []int{1, 1, 3, 1}, r.host.appended())
}

func TestAbortCancelsRunningReadsAndCommitsEachCallOnce(t *testing.T) {
	tracker := &probeTracker{}
	started := make(chan string, 8)
	r := newParallel(t, 0, []tools.Tool{
		tracker.block("read", started),
		tracker.block("ls", started),
		tracker.block("glob", started),
		tracker.block("grep", started),
	}, nil,
		step{calls: []llm.Part{
			call("c1", "read", `{}`),
			call("c2", "ls", `{}`),
			call("c3", "glob", `{}`),
			call("c4", "grep", `{}`),
			call("c5", "read", `{}`),
			call("c6", "ls", `{}`),
			call("c7", "glob", `{}`),
			call("c8", "grep", `{}`),
		}},
	)
	r.submit("explore")
	require.Eventually(t, func() bool { return len(started) >= 4 }, waitFor, tick)
	r.agent.Abort()
	r.settled(t)

	results := r.results(t)
	require.Len(t, results, 8)
	ids := resultIDs(results)
	require.Equal(t, []string{"c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8"}, ids)
	seen := map[string]bool{}
	for _, id := range ids {
		require.False(t, seen[id], "no call is committed twice: %s", id)
		seen[id] = true
	}
	for _, result := range results[:4] {
		require.Contains(t, result.Parts[0].Text, "cancelled while running", "a running call keeps its own result")
	}
	for _, result := range results[4:] {
		require.Equal(t, abortedText, result.Parts[0].Text, "a call that never started is aborted")
		require.Equal(t, "aborted", result.Parts[0].Summary)
		require.True(t, result.Parts[0].IsError)
	}
	require.Equal(t, ids, eventIDs(r.eventsOf(agent.EventToolEnded)))
	require.Equal(t, []int{1, 1, 8}, r.host.appended(), "aborted and actual results commit together")
	settled, _ := r.events.find(agent.EventSettled)
	require.True(t, settled.Aborted)
}

func TestWaitAgentKeepsBatchSequential(t *testing.T) {
	tracker := &probeTracker{}
	wait := agent.KernelTool{Spec: llm.ToolSpec{Name: protocol.ToolWaitAgent, Parameters: json.RawMessage(`{}`)}}
	r := newParallel(t, 0, []tools.Tool{
		tracker.sleep("read", 40*time.Millisecond),
	}, []agent.KernelTool{wait},
		step{calls: []llm.Part{
			call("c1", "read", `{}`),
			call("c2", protocol.ToolWaitAgent, `{}`),
			call("c3", "read", `{}`),
		}},
		step{text: "done"},
	)
	r.submit("wait")
	r.settled(t)

	peak, starts, ends := tracker.metrics()
	require.Equal(t, 1, peak, "wait_agent blocks, so the batch must stay sequential")
	require.Equal(t, []string{"read", "read"}, starts)
	require.Equal(t, []string{"read", "read"}, ends)
	calls := r.host.toolCalls()
	require.Len(t, calls, 1)
	require.Equal(t, protocol.ToolWaitAgent, calls[0].Name)
	require.Equal(t, []string{"c1", "c2", "c3"}, resultIDs(r.results(t)))
}

func TestReadOnlyWorkersBoundConcurrency(t *testing.T) {
	tracker := &probeTracker{}
	delay := 50 * time.Millisecond
	local := []tools.Tool{
		tracker.sleep("read", delay),
		tracker.sleep("ls", delay),
		tracker.sleep("glob", delay),
		tracker.sleep("grep", delay),
	}
	names := []string{"read", "ls", "glob", "grep"}
	calls := make([]llm.Part, 0, 8)
	for i := range 8 {
		calls = append(calls, call(fmt.Sprintf("c%d", i+1), names[i%len(names)], `{}`))
	}
	r := newParallel(t, 2, local, nil, step{calls: calls}, step{text: "done"})
	r.submit("explore")
	r.settled(t)

	peak, _, _ := tracker.metrics()
	require.Equal(t, 2, peak, "Options.ReadOnlyWorkers bounds the batch")
	require.Len(t, r.results(t), 8)
	require.Equal(t, []int{1, 1, 8, 1}, r.host.appended())
}

func TestKernelFailureStopsBatchWithoutCommitting(t *testing.T) {
	tracker := &probeTracker{}
	base := newHost()
	base.result = func(call agent.ToolCall) (tools.Result, error) {
		if call.Name == protocol.ToolTaskList {
			return tools.Result{}, agent.ErrLost
		}
		return tools.Result{Text: "ok"}, nil
	}
	h := &countingHost{host: base}
	p := &provider{steps: []step{{calls: []llm.Part{
		call("c1", "read", `{}`),
		call("c2", protocol.ToolTaskList, `{}`),
		call("c3", protocol.ToolTaskList, `{}`),
	}}}}
	events := &recorder{}
	a, err := agent.New(context.Background(), agent.Options{
		Host: h, Models: catalog{p}, Session: "session", Cwd: t.TempDir(), Root: false,
		Attachment: agent.Attachment{Name: "child", Tools: []agent.KernelTool{
			{Spec: llm.ToolSpec{Name: protocol.ToolTaskList, Parameters: json.RawMessage(`{}`)}},
		}},
		Tools:    []tools.Tool{tracker.sleep("read", 20*time.Millisecond)},
		Thinking: "high", Observer: events.observe,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	a.Submit(llm.UserText(llm.OriginTyped, "", "explore"))

	select {
	case runErr := <-done:
		require.ErrorIs(t, runErr, agent.ErrLost)
	case <-time.After(waitFor):
		t.Fatal("agent did not stop after ErrLost")
	}
	require.Empty(t, toolResultMessages(h.transcript("session")), "a lost lease commits no batch results")
	require.Equal(t, []int{1, 1}, h.appended())
	lost, ok := events.find(agent.EventLost)
	require.True(t, ok)
	require.ErrorIs(t, lost.Err, agent.ErrLost)
}
