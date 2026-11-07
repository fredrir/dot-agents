package llm

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
)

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
	PartImage      PartKind = "image"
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
	// OriginCompaction marks the synthetic summary that replaces messages
	// before a compaction boundary. It is never persisted as a transcript row.
	OriginCompaction Origin = "compaction"
)

type StopReason string

const (
	StopEnd     StopReason = "stop"
	StopLength  StopReason = "length"
	StopToolUse StopReason = "toolUse"
	StopError   StopReason = "error"
	StopAborted StopReason = "aborted"
)

// Part is one piece of a message. For PartImage, Text is an https URL or a data
// URL ("data:image/png;base64,..."), MIMEType and Name describe the file.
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
	MIMEType  string   `json:"mimeType,omitempty"`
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

// UserContent builds a user message from explicit parts, keeping their order.
func UserContent(origin Origin, sender string, parts ...Part) Message {
	return Message{Role: RoleUser, Origin: origin, Sender: sender, Parts: slices.Clone(parts)}
}

// ImagePart embeds raw image bytes as a data URL part. An empty mimeType is
// sniffed from data; an empty name is allowed.
func ImagePart(name, mimeType string, data []byte) Part {
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	return Part{
		Kind:     PartImage,
		Text:     "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
		MIMEType: mimeType,
		Name:     name,
	}
}

// ImageURLPart references an image by URL (https or data) without copying its bytes.
func ImageURLPart(name, url string) Part {
	return Part{Kind: PartImage, Text: url, Name: name}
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
