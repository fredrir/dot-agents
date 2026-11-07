package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
)

const (
	abortedResult = "aborted by the user"
	// defaultReadOnlyWorkers bounds how many read-only calls of one reply run at
	// once when Options.ReadOnlyWorkers is zero.
	defaultReadOnlyWorkers = 4
)

func (a *Agent) turn(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	a.mu.Lock()
	a.running, a.cancel = true, cancel
	a.resetDenialsLocked()
	a.mu.Unlock()
	a.observe(Event{Kind: EventRunStarted})
	a.report(parent, a.host.ReportActivity(context.WithoutCancel(parent), true))

	aborted, err := a.steps(ctx)

	a.mu.Lock()
	a.running, a.cancel = false, nil
	a.mu.Unlock()
	a.report(parent, a.host.ReportActivity(context.WithoutCancel(parent), false))
	a.observe(Event{Kind: EventSettled, Aborted: aborted || parent.Err() != nil})
	return err
}

func (a *Agent) steps(ctx context.Context) (bool, error) {
	for {
		if err := a.flushQueue(ctx); err != nil {
			return false, err
		}
		reply, err := a.request(ctx)
		if err != nil {
			return false, err
		}
		switch reply.StopReason {
		case llm.StopAborted:
			return true, nil
		case llm.StopError:
			return false, nil
		case llm.StopEnd, llm.StopLength, llm.StopToolUse:
		}
		calls := reply.ToolCalls()
		if len(calls) == 0 {
			if a.hasQueue() {
				continue
			}
			return false, nil
		}
		if a.readOnlyWorkers > 1 && readOnlyBatch(calls) {
			if err := a.runReadOnly(ctx, calls); err != nil {
				return false, err
			}
			if stopped(ctx) {
				return true, nil
			}
			continue
		}
		for i, call := range calls {
			if stopped(ctx) {
				return true, a.abortCalls(ctx, calls[i:])
			}
			result, err := a.execute(ctx, call)
			if err != nil {
				return false, err
			}
			a.observe(Event{Kind: EventToolEnded, Part: call, Message: result})
			if err := a.commit(ctx, result); err != nil {
				return false, err
			}
			if a.turnPaused() {
				if err := a.pauseRemaining(ctx, calls[i+1:]); err != nil {
					return false, err
				}
				return false, nil
			}
		}
		if stopped(ctx) {
			return true, nil
		}
	}
}

func stopped(ctx context.Context) bool { return ctx.Err() != nil }

// readOnlyBatch reports whether a reply's calls may run at once: every call is
// read-only and none is wait_agent, which blocks until another agent or the user
// acts. Mixed, mutating, delegating and unknown batches keep the sequential path,
// so approvals and dialogs also stay in call order.
func readOnlyBatch(calls []llm.Part) bool {
	if len(calls) < 2 {
		return false
	}
	for _, call := range calls {
		if ClassOf(call.Name) != ToolClassReadOnly || call.Name == protocol.ToolWaitAgent {
			return false
		}
	}
	return true
}

// runReadOnly runs one reply's read-only calls with at most a.readOnlyWorkers in
// flight. Results keep the call order: a call that never started because the turn
// was aborted becomes an aborted result, while a call already running keeps its
// own result. Tool errors stay per-call results; a kernel error cancels the batch
// and is returned before anything is committed. Events and the transcript commit
// happen on the turn goroutine, in call order, once every call finished.
func (a *Agent) runReadOnly(ctx context.Context, calls []llm.Part) error {
	results := make([]llm.Message, len(calls))
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		next    atomic.Int64
		wg      sync.WaitGroup
		mu      sync.Mutex
		failure error
	)
	for range max(1, min(a.readOnlyWorkers, len(calls))) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(calls) {
					return
				}
				if stopped(runCtx) {
					results[i] = llm.ToolResult(calls[i], abortedResult, "aborted", true)
					continue
				}
				result, err := a.execute(runCtx, calls[i])
				if err != nil {
					mu.Lock()
					if failure == nil {
						failure = err
					}
					mu.Unlock()
					cancel()
					return
				}
				results[i] = result
			}
		})
	}
	wg.Wait()
	if failure != nil {
		return failure
	}
	for i, call := range calls {
		a.observe(Event{Kind: EventToolEnded, Part: call, Message: results[i]})
	}
	return a.commit(ctx, results...)
}

func (a *Agent) flushQueue(ctx context.Context) error {
	a.mu.Lock()
	pending := a.queue
	a.queue = nil
	a.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	return a.commit(ctx, pending...)
}

func (a *Agent) abortCalls(ctx context.Context, calls []llm.Part) error {
	results := make([]llm.Message, 0, len(calls))
	for _, call := range calls {
		results = append(results, llm.ToolResult(call, abortedResult, "aborted", true))
	}
	return a.commit(ctx, results...)
}

// pauseRemaining closes out the rest of a reply after the denial brake fired,
// so every tool call still has a result and the turn can end without the model
// receiving an orphan call. Read-only calls stop too: the user asked the agent
// to wait for direction.
func (a *Agent) pauseRemaining(ctx context.Context, calls []llm.Part) error {
	if len(calls) == 0 {
		return nil
	}
	results := make([]llm.Message, 0, len(calls))
	for _, call := range calls {
		blocked := pausedBlocked(call)
		result := llm.ToolResult(call, blocked.Text, blocked.Summary, blocked.IsError)
		results = append(results, result)
		a.observe(Event{Kind: EventToolEnded, Part: call, Message: result})
	}
	return a.commit(ctx, results...)
}

func (a *Agent) request(ctx context.Context) (llm.Message, error) {
	a.mu.Lock()
	model, thinking := a.model, a.thinking
	history := slices.Clone(a.messages)
	a.mu.Unlock()
	req := llm.Request{
		Model: model.ID, System: a.prompt.System, Messages: requestMessages(history, model.Ref), Tools: a.toolbox.specs,
		Effort: effort(model, thinking), MaxTokens: model.MaxTokens,
	}
	var reply llm.Message
	for event := range model.Provider.Stream(ctx, req) {
		switch event.Kind {
		case llm.EventPayload:
			a.queueReceipt(event.Payload)
		case llm.EventText:
			a.observe(Event{Kind: EventTextDelta, Index: event.Index, Delta: event.Delta})
		case llm.EventThinking:
			a.observe(Event{Kind: EventThinkingDelta, Index: event.Index, Delta: event.Delta})
		case llm.EventToolCall:
			a.observe(Event{Kind: EventToolCallDelta, Index: event.Index, Part: event.Part})
		case llm.EventToolArguments:
		case llm.EventDone:
			reply = event.Message
		}
	}
	if reply.Role == "" {
		reply = llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopAborted}
		if ctx.Err() == nil {
			reply.StopReason, reply.Error = llm.StopError, "stream ended without a reply"
		}
	}
	reply.Model = model.Ref
	reply = a.label(reply)
	if err := a.commit(ctx, reply); err != nil {
		return llm.Message{}, err
	}
	for _, call := range reply.ToolCalls() {
		a.observe(Event{Kind: EventToolStarted, Part: call})
	}
	if reply.Usage != nil {
		a.mu.Lock()
		a.usage = *reply.Usage
		a.mu.Unlock()
		a.report(ctx, a.host.RecordUsage(context.WithoutCancel(ctx), *reply.Usage, reply.Usage.Context()))
	}
	return reply, nil
}

// label names each tool call for display and drops calls from replies that never finished.
func (a *Agent) label(reply llm.Message) llm.Message {
	unfinished := reply.StopReason == llm.StopAborted || reply.StopReason == llm.StopError
	parts := make([]llm.Part, 0, len(reply.Parts))
	for _, part := range reply.Parts {
		if part.Kind == llm.PartToolCall {
			if unfinished {
				continue
			}
			part.Label = a.toolbox.label(part)
		}
		parts = append(parts, part)
	}
	reply.Parts = parts
	return reply
}

// requestMessages keeps what the model may see: no empty or failed replies, and thinking only from the model replaying it.
func requestMessages(history []llm.Message, ref string) []llm.Message {
	out := make([]llm.Message, 0, len(history))
	for _, message := range history {
		if message.Role == llm.RoleAssistant {
			failed := message.StopReason == llm.StopAborted || message.StopReason == llm.StopError
			foreign := message.Model != ref
			message.Parts = slices.DeleteFunc(slices.Clone(message.Parts), func(part llm.Part) bool {
				return (failed && part.Kind != llm.PartText) || (foreign && part.Kind == llm.PartThinking)
			})
		}
		if len(message.Parts) == 0 {
			continue
		}
		out = append(out, message)
	}
	return out
}

func effort(model llm.Model, thinking string) string {
	if thinking == thinkingOff || !slices.Contains(model.Thinking, thinking) {
		return ""
	}
	return thinking
}

func (a *Agent) report(ctx context.Context, err error) {
	switch {
	case err == nil:
	case errors.Is(err, ErrLost):
		a.fail(err)
	case ctx.Err() == nil:
		a.log.Warn("kernel call", "err", err)
	}
}

func (a *Agent) queueReceipt(payload []byte) {
	select {
	case <-a.receipts:
	default:
	}
	select {
	case a.receipts <- payload:
	default:
	}
}

func (a *Agent) recordRequests(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case payload := <-a.receipts:
			a.report(ctx, a.host.RecordRequest(ctx, payload, a.prompt.Files))
		}
	}
}
