package llm

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"time"
)

type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type Request struct {
	Model     string
	System    string
	Messages  []Message
	Tools     []ToolSpec
	Effort    string
	MaxTokens int64
}

type EventKind int

const (
	EventPayload EventKind = iota + 1
	EventText
	EventThinking
	EventToolCall
	EventToolArguments
	EventDone
)

// Event is one step of a stream; the last event is always EventDone, carrying failures as data.
type Event struct {
	Kind    EventKind
	Index   int
	Delta   string
	Part    Part
	Payload []byte
	Message Message
}

type Provider interface {
	Stream(ctx context.Context, req Request) iter.Seq[Event]
}

// Builder assembles a streamed assistant message from provider-keyed fragments.
type Builder struct {
	yield   func(Event) bool
	model   string
	parts   []Part
	index   map[string]int
	stopped bool
}

func NewBuilder(model string, yield func(Event) bool) *Builder {
	return &Builder{yield: yield, model: model, index: map[string]int{}}
}

func (b *Builder) emit(event Event) {
	if !b.stopped && !b.yield(event) {
		b.stopped = true
	}
}

func (b *Builder) Stopped() bool { return b.stopped }

func (b *Builder) Payload(payload []byte) { b.emit(Event{Kind: EventPayload, Payload: payload}) }

func (b *Builder) part(key string, kind PartKind) (int, bool) {
	if i, ok := b.index[key]; ok {
		return i, false
	}
	b.parts = append(b.parts, Part{Kind: kind})
	b.index[key] = len(b.parts) - 1
	return len(b.parts) - 1, true
}

func (b *Builder) Text(key, delta string) {
	if delta == "" {
		return
	}
	i, _ := b.part(key, PartText)
	b.parts[i].Text += delta
	b.emit(Event{Kind: EventText, Index: i, Delta: delta})
}

func (b *Builder) Thinking(key, delta string) {
	if delta == "" {
		return
	}
	i, _ := b.part(key, PartThinking)
	b.parts[i].Text += delta
	b.emit(Event{Kind: EventThinking, Index: i, Delta: delta})
}

// Signature stores opaque provider state that must be replayed with a thinking part.
func (b *Builder) Signature(key, id, signature string) {
	i, _ := b.part(key, PartThinking)
	b.parts[i].ID = id
	b.parts[i].Signature = signature
}

func (b *Builder) ToolCall(key, id, name string) {
	i, created := b.part(key, PartToolCall)
	if id != "" {
		b.parts[i].ID = id
	}
	if name != "" {
		b.parts[i].Name = name
	}
	if created {
		b.emit(Event{Kind: EventToolCall, Index: i, Part: b.parts[i]})
	}
}

func (b *Builder) Arguments(key, delta string) {
	if delta == "" {
		return
	}
	i, _ := b.part(key, PartToolCall)
	b.parts[i].Arguments += delta
	b.emit(Event{Kind: EventToolArguments, Index: i, Delta: delta})
}

// SetArguments replaces streamed arguments with the provider's final value.
func (b *Builder) SetArguments(key, arguments string) {
	i, _ := b.part(key, PartToolCall)
	b.parts[i].Arguments = arguments
}

func (b *Builder) Message(stop StopReason, usage *Usage, err error) Message {
	parts := make([]Part, 0, len(b.parts))
	for _, part := range b.parts {
		if part.Kind == PartToolCall && part.Arguments == "" {
			part.Arguments = "{}"
		}
		if part.Kind == PartThinking && part.Text == "" && part.Signature == "" {
			continue
		}
		parts = append(parts, part)
	}
	message := Message{Role: RoleAssistant, Parts: parts, Model: b.model, Usage: usage, StopReason: stop, Time: time.Now().UnixMilli()}
	if len(message.ToolCalls()) > 0 && stop == StopEnd {
		message.StopReason = StopToolUse
	}
	if err != nil {
		message.StopReason, message.Error = StopError, err.Error()
		if errors.Is(err, context.Canceled) {
			message.StopReason, message.Error = StopAborted, ""
		}
	}
	return message
}

func (b *Builder) Finish(stop StopReason, usage *Usage, err error) {
	b.emit(Event{Kind: EventDone, Message: b.Message(stop, usage, err)})
}

type Model struct {
	Ref           string
	ID            string
	Name          string
	Provider      Provider
	ContextWindow int64
	MaxTokens     int64
	Thinking      []string
}
