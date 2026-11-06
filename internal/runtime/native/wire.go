package native

import "encoding/json"

const (
	CommandInit   = "init"
	CommandPrompt = "prompt"
	CommandAbort  = "abort"
)

const (
	EventSession     = "session"
	EventRunStarted  = "run_started"
	EventToolStarted = "tool_started"
	EventToolEnded   = "tool_ended"
	EventAssistant   = "assistant"
	EventSettled     = "settled"
	EventRejected    = "rejected"
)

const (
	FlagSession   = "--session"
	FlagSessionID = "--session-id"
	FlagModel     = "--model"
	FlagThinking  = "--thinking"
)

// Command is one stdin record from the kernel to a native agent process.
type Command struct {
	Type string          `json:"type"`
	Text string          `json:"text,omitempty"`
	Init json.RawMessage `json:"init,omitempty"`
}

// Event is one stdout record from a native agent process to the kernel.
type Event struct {
	Type       string         `json:"type"`
	Session    string         `json:"session,omitempty"`
	ToolCallID string         `json:"toolCallId,omitempty"`
	ToolName   string         `json:"toolName,omitempty"`
	ToolLabel  string         `json:"toolLabel,omitempty"`
	ToolArgs   map[string]any `json:"toolArgs,omitempty"`
	Text       string         `json:"text,omitempty"`
	StopReason string         `json:"stopReason,omitempty"`
	Error      string         `json:"error,omitempty"`
	Aborted    bool           `json:"aborted,omitempty"`
}
