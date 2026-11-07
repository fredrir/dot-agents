package agent

import "github.com/fredrir/dot-agents/internal/llm"

type EventKind int

const (
	EventRunStarted EventKind = iota + 1
	EventMessage
	EventTextDelta
	EventThinkingDelta
	EventToolCallDelta
	EventToolStarted
	EventToolEnded
	EventSettled
	EventRestored
	EventLost
	EventApprovalRequested
	EventApprovalResolved
	EventCompacted
	EventCompactionUndone
)

type Event struct {
	Kind      EventKind
	Message   llm.Message
	Index     int
	Delta     string
	Part      llm.Part
	Aborted   bool
	Texts     []string
	Err       error
	Approval  *ApprovalRequest
	Decision  Decision
	Cancelled bool
	TimedOut  bool
	Before     int64
	After      int64
	Summary    string
	Messages   int
	Compaction *CompactionInfo
}

type Status struct {
	Running  bool
	Model    llm.Model
	Thinking string
	Usage    llm.Usage
	Queued   int
	Mode     Mode
	Context ContextEstimate
}
