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
	// EventCompacted reports that the model-facing context was replaced by a
	// summary plus recent messages. Full history remains in Messages().
	EventCompacted
	// EventCompactionUndone reports that a summary boundary was removed; the
	// full transcript (or the previous persisted boundary) is used again.
	EventCompactionUndone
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
	// Before and After are context token estimates around a compaction;
	// Summary is the model-facing summary and Messages is how many earlier
	// messages the summary now covers.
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
	// Context is the governor's estimate for the next request, including the
	// active summary boundary and the auto-compaction threshold.
	Context ContextEstimate
}
