package agent

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tools"
)

// ErrLost means another process holds this agent's lease or the kernel is gone; the agent must stop.
var ErrLost = errors.New("kernel lease lost")

type KernelTool struct {
	Spec         llm.ToolSpec
	ForkSnapshot bool
}

type Attachment struct {
	Name         string
	Tools        []KernelTool
	SystemPrompt string
	Identity     string
}

type ToolCall struct {
	ID          string
	Name        string
	Arguments   json.RawMessage
	ForkSession string
	Model       string
	Thinking    string
}

type InboxMessage struct {
	Seq    int64
	Kind   string
	Sender string
	Parts  []string
}

type ContextFile struct {
	Path  string
	Chars int64
}

// Host is the kernel as seen by one attached agent.
type Host interface {
	CallTool(ctx context.Context, call ToolCall) (tools.Result, error)
	WaitInbox(ctx context.Context) error
	PullInbox(ctx context.Context) ([]InboxMessage, error)
	AckInbox(ctx context.Context, seqs []int64) error
	ReadTranscript(ctx context.Context, session string) ([]llm.Message, error)
	AppendTranscript(ctx context.Context, session string, messages ...llm.Message) error
	RecordRequest(ctx context.Context, payload []byte, files []ContextFile) error
	RecordUsage(ctx context.Context, usage llm.Usage, contextTokens int64) error
	ReportActivity(ctx context.Context, running bool) error
}

type Models interface {
	Resolve(ref string) (llm.Model, error)
}
