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
	// EventApprovalRequested asks the UI to open a permission dialog for
	// Event.Approval. The agent blocks until Decide, Resolve, an Approvals
	// handler or cancellation answers it.
	EventApprovalRequested
	// EventApprovalResolved reports the answer in Event.Decision; Event.Cancelled
	// is set when the turn was aborted before anyone answered and Event.TimedOut
	// when Options.ApprovalTimeout expired.
	EventApprovalResolved
)

// Event reports agent progress. EventMessage carries every message committed to the transcript.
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
}

type Status struct {
	Running  bool
	Model    llm.Model
	Thinking string
	Usage    llm.Usage
	Queued   int
	Mode     Mode
}
