package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/tools"
)

// Mode selects how the agent treats tool calls that can change the workspace.
//
//   - ModeNormal asks the user through Approvals before root agents run a
//     mutating or delegating tool. Child agents do not ask: the root already
//     approved the delegation that started them.
//   - ModePlan refuses mutating, delegating and kernel state-changing tools and
//     tells the model to present a plan instead. Read-only tools still run.
//   - ModeAuto runs every tool without asking.
type Mode string

const (
	ModeNormal Mode = "normal"
	ModePlan   Mode = "plan"
	ModeAuto   Mode = "auto"
)

// ParseMode converts a command-palette or config value; unknown values report false.
func ParseMode(value string) (Mode, bool) {
	switch Mode(value) {
	case ModeNormal, ModePlan, ModeAuto:
		return Mode(value), true
	}
	return ModeNormal, false
}

func normalizeMode(mode Mode) Mode {
	switch mode {
	case ModePlan, ModeAuto:
		return mode
	default:
		return ModeNormal
	}
}

// ToolClass groups tools by the risk of running them.
type ToolClass int

const (
	// ToolClassOther is a tool the agent may run without special treatment.
	ToolClassOther ToolClass = iota
	// ToolClassReadOnly only observes the workspace or the team.
	ToolClassReadOnly
	// ToolClassMutating changes files or shared kernel state.
	ToolClassMutating
	// ToolClassDelegation starts or steers another agent.
	ToolClassDelegation
)

var toolClasses = map[string]ToolClass{
	"read": ToolClassReadOnly,
	"ls":   ToolClassReadOnly,
	"list": ToolClassReadOnly,
	"glob": ToolClassReadOnly,
	"grep": ToolClassReadOnly,

	protocol.ToolListAgents: ToolClassReadOnly,
	protocol.ToolTaskList:   ToolClassReadOnly,
	protocol.ToolTaskGet:    ToolClassReadOnly,
	protocol.ToolWaitAgent:  ToolClassReadOnly,

	"edit":  ToolClassMutating,
	"write": ToolClassMutating,
	"bash":  ToolClassMutating,

	protocol.ToolTaskCreate:   ToolClassMutating,
	protocol.ToolTaskUpdate:   ToolClassMutating,
	protocol.ToolPin:          ToolClassMutating,
	protocol.ToolUnpin:        ToolClassMutating,
	protocol.ToolAnswerDialog: ToolClassMutating,

	protocol.ToolSubagent:       ToolClassDelegation,
	protocol.ToolSubagentFork:   ToolClassDelegation,
	protocol.ToolSendMessage:    ToolClassDelegation,
	protocol.ToolInterruptAgent: ToolClassDelegation,
}

// ClassOf reports the risk class of a local or kernel tool. Classification is by
// tool name, so an unknown custom tool is ToolClassOther and is never gated.
func ClassOf(tool string) ToolClass {
	if class, ok := toolClasses[tool]; ok {
		return class
	}
	return ToolClassOther
}

func (c ToolClass) String() string {
	switch c {
	case ToolClassReadOnly:
		return "read-only"
	case ToolClassMutating:
		return "mutating"
	case ToolClassDelegation:
		return "delegation"
	default:
		return "other"
	}
}

// Decision is the answer to one ApprovalRequest.
type Decision int

const (
	// Deny refuses the tool call; the model sees a synthetic permission result.
	Deny Decision = iota
	// AllowOnce runs this single call.
	AllowOnce
	// AllowAlways runs this call and later calls of the same tool and class for
	// the rest of the agent's life. It is not persisted across restarts.
	AllowAlways
)

func (d Decision) String() string {
	switch d {
	case AllowOnce:
		return "allow-once"
	case AllowAlways:
		return "allow-always"
	default:
		return "deny"
	}
}

// ApprovalRequest describes one tool call that needs a user decision.
type ApprovalRequest struct {
	CallID    string
	Tool      string
	Label     string
	Arguments json.RawMessage
	Class     ToolClass
	Preview   string
}

// Approvals asks the user whether a tool call may run. A returned error, a
// cancelled context and an invalid decision all mean Deny.
//
// Request runs on its own goroutine and must respect ctx. Implementations may
// answer immediately or block until the user chooses. A TUI that renders its own
// modal can leave Approvals nil, listen for EventApprovalRequested and answer
// through Agent.Decide/Resolve; leaving Approvals nil and never answering blocks
// the turn until it is aborted.
type Approvals interface {
	Request(ctx context.Context, req ApprovalRequest) (Decision, error)
}

type alwaysKey struct {
	tool  string
	class ToolClass
}

type pendingApproval struct {
	request  ApprovalRequest
	decision chan Decision
}

// Mode reports the current execution mode.
func (a *Agent) Mode() Mode {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mode
}

// SetMode changes the execution mode and settles requests that are already
// pending: switching to auto allows them once, switching to plan denies them.
func (a *Agent) SetMode(mode Mode) {
	mode = normalizeMode(mode)
	a.mu.Lock()
	a.mode = mode
	ids := slices.Clone(a.pendingOrder)
	a.mu.Unlock()
	switch mode {
	case ModeAuto:
		for _, id := range ids {
			a.Resolve(id, AllowOnce)
		}
	case ModePlan:
		for _, id := range ids {
			a.Resolve(id, Deny)
		}
	case ModeNormal:
	}
}

// SetApprovals replaces the approval handler. Pass nil to rely solely on events
// and Agent.Decide, as the TUI does.
func (a *Agent) SetApprovals(approvals Approvals) {
	a.mu.Lock()
	a.approvals = approvals
	a.mu.Unlock()
}

// SetAlwaysAllowed remembers that this tool and class may run without asking for
// the rest of the agent's life. It is not persisted.
func (a *Agent) SetAlwaysAllowed(tool string, class ToolClass) {
	a.mu.Lock()
	if a.always == nil {
		a.always = map[alwaysKey]bool{}
	}
	a.always[alwaysKey{tool: tool, class: class}] = true
	a.mu.Unlock()
}

// PendingApprovals lists unresolved requests in the order they were made, so a
// TUI can restore a permission modal after a redraw or reconnect.
func (a *Agent) PendingApprovals() []ApprovalRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]ApprovalRequest, 0, len(a.pendingOrder))
	for _, id := range a.pendingOrder {
		pending, ok := a.pending[id]
		if !ok {
			continue
		}
		request := pending.request
		request.Arguments = slices.Clone(request.Arguments)
		out = append(out, request)
	}
	return out
}

// Decide answers a pending request. It is a no-op when callID is unknown, which
// happens when the turn was already aborted or the request resolved.
func (a *Agent) Decide(callID string, decision Decision) { a.Resolve(callID, decision) }

// Resolve answers a pending request and reports whether it was still waiting.
func (a *Agent) Resolve(callID string, decision Decision) bool {
	a.mu.Lock()
	pending, ok := a.pending[callID]
	a.mu.Unlock()
	if !ok {
		return false
	}
	if decision != AllowOnce && decision != AllowAlways {
		decision = Deny
	}
	select {
	case pending.decision <- decision:
		return true
	default:
		return false
	}
}

// gate reports whether the call must be replaced with a synthetic result. It is
// called before local tools and before kernel tools, so plan mode cannot leak
// changes through delegation.
func (a *Agent) gate(ctx context.Context, call llm.Part) (tools.Result, bool) {
	class := ClassOf(call.Name)
	a.mu.Lock()
	mode, root := a.mode, a.root
	allowed := a.always[alwaysKey{tool: call.Name, class: class}]
	a.mu.Unlock()
	switch mode {
	case ModeAuto:
		return tools.Result{}, false
	case ModePlan:
		if class == ToolClassMutating || class == ToolClassDelegation {
			return planBlocked(call, class, a.toolbox.label(call)), true
		}
		return tools.Result{}, false
	case ModeNormal:
	}
	if !root || class == ToolClassOther || class == ToolClassReadOnly || allowed {
		return tools.Result{}, false
	}
	decision, cancelled := a.ask(ctx, call, class)
	switch {
	case decision == AllowOnce || decision == AllowAlways:
		return tools.Result{}, false
	case cancelled:
		return cancelledBlocked(call), true
	default:
		return deniedBlocked(call), true
	}
}

// ask registers a pending request, emits its events and waits for a decision.
// cancelled reports that the turn ended before anyone answered.
func (a *Agent) ask(ctx context.Context, call llm.Part, class ToolClass) (decision Decision, cancelled bool) {
	request := ApprovalRequest{
		CallID: call.ID, Tool: call.Name, Label: a.toolbox.label(call),
		Arguments: slices.Clone(json.RawMessage(call.Arguments)), Class: class,
		Preview: approvalPreview(call),
	}
	pending := &pendingApproval{request: request, decision: make(chan Decision, 1)}
	a.mu.Lock()
	if a.pending == nil {
		a.pending = map[string]*pendingApproval{}
	}
	callID := request.CallID
	if callID == "" {
		callID = "approval"
	}
	for a.pending[callID] != nil {
		callID += "*"
	}
	request.CallID = callID
	pending.request.CallID = callID
	a.pending[callID] = pending
	a.pendingOrder = append(a.pendingOrder, callID)
	approvals := a.approvals
	a.mu.Unlock()
	a.observe(Event{Kind: EventApprovalRequested, Approval: &pending.request})

	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if approvals != nil {
		go func() {
			answer, err := approvals.Request(requestCtx, request)
			if err != nil {
				a.Resolve(callID, Deny)
				return
			}
			a.Resolve(callID, answer)
		}()
	}
	select {
	case decision = <-pending.decision:
		if decision != AllowOnce && decision != AllowAlways {
			decision = Deny
		}
	case <-ctx.Done():
		decision, cancelled = Deny, true
	}
	a.mu.Lock()
	delete(a.pending, callID)
	a.pendingOrder = slices.DeleteFunc(a.pendingOrder, func(id string) bool { return id == callID })
	if decision == AllowAlways {
		a.always[alwaysKey{tool: request.Tool, class: class}] = true
	}
	a.mu.Unlock()
	a.observe(Event{Kind: EventApprovalResolved, Approval: &pending.request, Decision: decision, Cancelled: cancelled})
	return decision, cancelled
}

func planBlocked(call llm.Part, class ToolClass, label string) tools.Result {
	action := call.Name
	if label != "" {
		action += " " + label
	}
	text := "plan mode: no changes were made; present a plan and ask the user to switch modes (ctrl+m).\n\n" +
		"attempted: " + action + " (" + class.String() + ")"
	if args := strings.TrimSpace(call.Arguments); args != "" && args != "{}" {
		text += "\narguments: " + clip(args, 600)
	}
	return tools.Result{Text: text, Summary: "plan mode"}
}

func deniedBlocked(call llm.Part) tools.Result {
	return tools.Result{
		Text:    "permission denied: " + call.Name + " was not run. The user declined this action; continue without it or ask the user.",
		Summary: "denied",
	}
}

func cancelledBlocked(call llm.Part) tools.Result {
	return tools.Result{
		Text:    "permission denied: " + call.Name + " was not run because the request was cancelled.",
		Summary: "cancelled",
	}
}

// approvalPreview renders the proposed change without touching the workspace.
func approvalPreview(call llm.Part) string {
	raw := json.RawMessage(call.Arguments)
	switch call.Name {
	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(raw, &args) == nil && strings.TrimSpace(args.Command) != "" {
			return "$ " + clip(strings.TrimSpace(args.Command), 800)
		}
	case "edit":
		var args struct {
			Path      string `json:"path"`
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return args.Path + "\n" + prefixed(args.OldString, "- ") + "\n" + prefixed(args.NewString, "+ ")
		}
	case "write":
		var args struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return args.Path + " (" + textLines(args.Content) + ")\n" + prefixed(args.Content, "| ")
		}
	}
	return clip(strings.TrimSpace(string(raw)), 800)
}

func prefixed(text, prefix string) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) > 6 {
		lines = append(lines[:6], fmt.Sprintf("... %d more lines", len(lines)-6))
	}
	for i, line := range lines {
		lines[i] = prefix + clip(line, 200)
	}
	return strings.Join(lines, "\n")
}

func textLines(text string) string {
	if text == "" {
		return "empty file"
	}
	count := strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
	if count == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", count)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "..."
}
