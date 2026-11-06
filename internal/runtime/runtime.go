package runtime

import "context"

type Spec struct {
	AgentID       string
	Cwd           string
	SessionDir    string
	SessionFile   string
	SessionID     string
	Model         string
	Thinking      string
	Extensions    []string
	HasExtensions bool
	BridgeEntry   string
	Env           []string
	Prompt        string
}

type EventKind int

const (
	EventSession EventKind = iota + 1
	EventRunStarted
	EventToolStarted
	EventToolEnded
	EventAssistant
	EventSettled
	EventPromptRejected
	EventExited
)

type Event struct {
	Kind         EventKind
	SessionFile  string
	ToolCallID   string
	ToolName     string
	ToolLabel    string
	ToolArgs     map[string]any
	Text         string
	StopReason   string
	ErrorMessage string
	Aborted      bool
	Err          error
	Stderr       string
}

type Process interface {
	Events() <-chan Event
	Abort() error
	Stop(ctx context.Context) error
}

type Runtime interface {
	Start(ctx context.Context, spec Spec) (Process, error)
}
