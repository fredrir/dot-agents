package llm

import "strings"

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type PartKind string

const (
	PartText       PartKind = "text"
	PartThinking   PartKind = "thinking"
	PartToolCall   PartKind = "toolCall"
	PartToolResult PartKind = "toolResult"
)

// Origin tells why a user-role message exists; empty means the user typed it.
type Origin string

const (
	OriginTyped    Origin = ""
	OriginIdentity Origin = "identity"
	OriginTask     Origin = "task"
	OriginMessage  Origin = "message"
	OriginNotice   Origin = "notice"
	OriginUser     Origin = "user"
	OriginSystem   Origin = "system"
)

type StopReason string

const (
	StopEnd     StopReason = "stop"
	StopLength  StopReason = "length"
	StopToolUse StopReason = "toolUse"
	StopError   StopReason = "error"
	StopAborted StopReason = "aborted"
)

type Part struct {
	Kind      PartKind `json:"kind"`
	Text      string   `json:"text,omitempty"`
	ID        string   `json:"id,omitempty"`
	Name      string   `json:"name,omitempty"`
	Arguments string   `json:"arguments,omitempty"`
	IsError   bool     `json:"isError,omitempty"`
	Signature string   `json:"signature,omitempty"`
	Label     string   `json:"label,omitempty"`
	Summary   string   `json:"summary,omitempty"`
}

type Usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
}

func (u Usage) Context() int64 { return u.Input + u.CacheRead + u.CacheWrite + u.Output }

type Message struct {
	Role       Role       `json:"role"`
	Parts      []Part     `json:"parts"`
	Origin     Origin     `json:"origin,omitempty"`
	Sender     string     `json:"sender,omitempty"`
	Model      string     `json:"model,omitempty"`
	Usage      *Usage     `json:"usage,omitempty"`
	StopReason StopReason `json:"stopReason,omitempty"`
	Error      string     `json:"error,omitempty"`
	Time       int64      `json:"time,omitempty"`
}

func UserText(origin Origin, sender, text string) Message {
	return Message{Role: RoleUser, Origin: origin, Sender: sender, Parts: []Part{{Kind: PartText, Text: text}}}
}

func ToolResult(call Part, text, summary string, isError bool) Message {
	return Message{Role: RoleTool, Parts: []Part{{
		Kind: PartToolResult, ID: call.ID, Name: call.Name, Text: text, Summary: summary, IsError: isError,
	}}}
}

func (m Message) Text() string {
	var texts []string
	for _, part := range m.Parts {
		if part.Kind == PartText && part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.TrimSpace(strings.Join(texts, "\n"))
}

func (m Message) ToolCalls() []Part {
	var calls []Part
	for _, part := range m.Parts {
		if part.Kind == PartToolCall {
			calls = append(calls, part)
		}
	}
	return calls
}
