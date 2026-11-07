package agent

import (
	"fmt"
	"slices"

	"github.com/fredrir/dot-agents/internal/llm"
)

// Queued returns a snapshot of the messages waiting for the current or next
// turn. Inbox notices and other non-typed messages are included.
func (a *Agent) Queued() []llm.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneMessages(a.queue)
}

// UpdateQueued replaces the text of a queued user message, keeping its origin,
// sender and time. Only OriginTyped messages can be edited; the queue is not
// woken because the message will be picked up by the next step anyway.
func (a *Agent) UpdateQueued(index int, text string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if index < 0 || index >= len(a.queue) {
		return fmt.Errorf("queued message %d out of range", index)
	}
	if a.queue[index].Origin != llm.OriginTyped {
		return fmt.Errorf("queued message %d is not user input", index)
	}
	a.queue[index].Parts = []llm.Part{{Kind: llm.PartText, Text: text}}
	return nil
}

// RemoveQueued removes and returns one queued message, typed or not.
func (a *Agent) RemoveQueued(index int) (llm.Message, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if index < 0 || index >= len(a.queue) {
		return llm.Message{}, fmt.Errorf("queued message %d out of range", index)
	}
	message := cloneMessages(a.queue[index : index+1])[0]
	a.queue = slices.Delete(a.queue, index, index+1)
	return message, nil
}

// ClearQueued drops every queued message and returns the user-typed ones so the
// app can restore them as drafts. Inbox notices are dropped without being
// returned; the turn that was going to consume them is still running.
func (a *Agent) ClearQueued() []llm.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := make([]llm.Message, 0, len(a.queue))
	for _, message := range a.queue {
		if message.Origin == llm.OriginTyped {
			removed = append(removed, cloneMessages([]llm.Message{message})[0])
		}
	}
	a.queue = nil
	return removed
}

func cloneMessages(messages []llm.Message) []llm.Message {
	out := make([]llm.Message, len(messages))
	for i, message := range messages {
		message.Parts = slices.Clone(message.Parts)
		out[i] = message
	}
	return out
}
