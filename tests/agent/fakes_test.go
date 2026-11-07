package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tools"
)

const (
	waitFor = 5 * time.Second
	tick    = 5 * time.Millisecond
	ref     = "fake/model"
)

type host struct {
	mu          sync.Mutex
	transcripts map[string][]llm.Message
	calls       []agent.ToolCall
	inbox       []agent.InboxMessage
	acked       []int64
	activity    []bool
	wake        chan struct{}
	result      func(agent.ToolCall) (tools.Result, error)
}

func newHost() *host {
	return &host{transcripts: map[string][]llm.Message{}, wake: make(chan struct{}, 1)}
}

func (h *host) CallTool(ctx context.Context, call agent.ToolCall) (tools.Result, error) {
	h.mu.Lock()
	h.calls = append(h.calls, call)
	result := h.result
	h.mu.Unlock()
	if result == nil {
		return tools.Result{Text: "ok"}, nil
	}
	return result(call)
}

func (h *host) WaitInbox(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.wake:
		return nil
	}
}

func (h *host) deliver(message agent.InboxMessage) {
	h.deliverAll(message)
}

// deliverAll queues a whole batch under one lock, so the next pull sees every
// message in it. deliver alone races the deliver goroutine and cannot test
// grouping deterministically.
func (h *host) deliverAll(messages ...agent.InboxMessage) {
	h.mu.Lock()
	h.inbox = append(h.inbox, messages...)
	h.mu.Unlock()
	h.wake <- struct{}{}
}

func (h *host) PullInbox(context.Context) ([]agent.InboxMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agent.InboxMessage(nil), h.inbox...), nil
}

func (h *host) AckInbox(_ context.Context, seqs []int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.acked = append(h.acked, seqs...)
	h.inbox = nil
	return nil
}

func (h *host) ReadTranscript(_ context.Context, session string) ([]llm.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]llm.Message(nil), h.transcripts[session]...), nil
}

func (h *host) AppendTranscript(_ context.Context, session string, messages ...llm.Message) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.transcripts[session] = append(h.transcripts[session], messages...)
	return nil
}

func (h *host) RecordRequest(context.Context, []byte, []agent.ContextFile) error { return nil }

func (h *host) RecordUsage(context.Context, llm.Usage, int64) error { return nil }

func (h *host) ReportActivity(_ context.Context, running bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.activity = append(h.activity, running)
	return nil
}

func (h *host) transcript(session string) []llm.Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]llm.Message(nil), h.transcripts[session]...)
}

func (h *host) toolCalls() []agent.ToolCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agent.ToolCall(nil), h.calls...)
}

// step scripts one model reply; block, when set, holds the stream open until it closes or ctx ends.
type step struct {
	text     string
	thinking string
	calls    []llm.Part
	block    chan struct{}
	err      string
}

type provider struct {
	mu       sync.Mutex
	steps    []step
	requests []llm.Request
	window   int64
}

func (p *provider) Stream(ctx context.Context, req llm.Request) iter.Seq[llm.Event] {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	next := step{text: "done"}
	if len(p.steps) > 0 {
		next, p.steps = p.steps[0], p.steps[1:]
	}
	p.mu.Unlock()
	return func(yield func(llm.Event) bool) {
		b := llm.NewBuilder(req.Model, yield)
		b.Payload([]byte(`{}`))
		b.Thinking("thinking", next.thinking)
		b.Text("text", next.text)
		for _, call := range next.calls {
			b.ToolCall(call.ID, call.ID, call.Name)
			b.Arguments(call.ID, call.Arguments)
		}
		if next.block != nil {
			select {
			case <-next.block:
			case <-ctx.Done():
				b.Finish(llm.StopAborted, nil, ctx.Err())
				return
			}
		}
		if next.err != "" {
			b.Finish(llm.StopError, nil, errors.New(next.err))
			return
		}
		b.Finish(llm.StopEnd, &llm.Usage{Input: 10, Output: 5}, nil)
	}
}

func (p *provider) request(i int) llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests[i]
}

func (p *provider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

type catalog struct{ provider *provider }

func (c catalog) Resolve(string) (llm.Model, error) {
	return llm.Model{
		Ref: ref, ID: "model", Name: "Model", Provider: c.provider, Thinking: []string{"high"},
		ContextWindow: c.provider.window,
	}, nil
}

type echo struct{}

func (echo) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "echo", Description: "Echo text.", Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (echo) Label(args json.RawMessage) string { return "label:" + string(args) }

func (echo) Run(_ context.Context, args json.RawMessage) tools.Result {
	return tools.Result{Text: "echoed " + string(args), Summary: "1 line"}
}

type recorder struct {
	mu     sync.Mutex
	events []agent.Event
}

func (r *recorder) observe(event agent.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *recorder) find(kind agent.EventKind) (agent.Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, event := range r.events {
		if event.Kind == kind {
			return event, true
		}
	}
	return agent.Event{}, false
}

type rig struct {
	host     *host
	provider *provider
	events   *recorder
	agent    *agent.Agent
}

func start(t *testing.T, root bool, kernelTools []agent.KernelTool, steps ...step) rig {
	t.Helper()
	return launch(t, root, kernelTools, nil, steps...)
}

func launch(t *testing.T, root bool, kernelTools []agent.KernelTool, history []llm.Message, steps ...step) rig {
	t.Helper()
	r := rig{host: newHost(), provider: &provider{steps: steps}, events: &recorder{}}
	r.host.transcripts["session"] = history
	a, err := agent.New(context.Background(), agent.Options{
		Host: r.host, Models: catalog{r.provider}, Session: "session", Cwd: t.TempDir(), Root: root,
		Attachment: agent.Attachment{Name: "lead", Identity: "You are the root agent.", Tools: kernelTools},
		Tools:      []tools.Tool{echo{}}, Thinking: "high", Observer: r.events.observe, Mode: agent.ModeAuto,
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

func (r rig) settled(t *testing.T, turns int) {
	t.Helper()
	require.Eventually(t, func() bool {
		r.events.mu.Lock()
		defer r.events.mu.Unlock()
		count := 0
		for _, event := range r.events.events {
			if event.Kind == agent.EventSettled {
				count++
			}
		}
		return count >= turns && !r.agent.Status().Running
	}, waitFor, tick)
}

func roles(messages []llm.Message) []llm.Role {
	out := make([]llm.Role, 0, len(messages))
	for _, message := range messages {
		out = append(out, message.Role)
	}
	return out
}
