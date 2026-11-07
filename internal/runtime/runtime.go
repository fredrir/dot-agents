package runtime

import "context"

type Spec struct {
	AgentID        string
	Cwd            string
	SessionDir     string
	SessionFile    string
	ForkFrom       string
	SessionID      string
	ForwardDialogs bool
	Model          string
	Thinking       string
	Mode           string
	Extensions     []string
	HasExtensions  bool
	BridgeEntry    string
	Env            []string
	Prompt         string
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
	EventDialog
	EventExited
)

type Dialog struct {
	RequestID   string   `json:"-"`
	Method      string   `json:"method"`
	Title       string   `json:"title,omitempty"`
	Message     string   `json:"message,omitempty"`
	Options     []string `json:"options,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Prefill     string   `json:"prefill,omitempty"`
	TimeoutMS   int64    `json:"timeoutMs,omitempty"`
}

type Answer struct {
	Value     *string `json:"value,omitempty"`
	Confirmed *bool   `json:"confirmed,omitempty"`
	Cancelled bool    `json:"cancelled,omitempty"`
}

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
	Dialog       *Dialog
	Err          error
	Stderr       string
}

type Process interface {
	Events() <-chan Event
	Abort() error
	AnswerDialog(requestID string, answer Answer) error
	Stop(ctx context.Context) error
}

// ModeSetter is implemented by processes that can apply a live execution-mode
// change. Runtimes that enforce their own mode may omit it; the kernel then only
// applies the mode to processes started later.
type ModeSetter interface {
	SetMode(mode string) error
}

type Runtime interface {
	Start(ctx context.Context, spec Spec) (Process, error)
}
