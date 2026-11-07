package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/tools"
)

const (
	// defaultApprovalTimeout prevents a forgotten permission dialog from
	// blocking a turn forever. Options.ApprovalTimeout overrides it.
	defaultApprovalTimeout = 10 * time.Minute
	// maxConsecutiveDenials and maxTurnDenials pause a turn that keeps hitting
	// the approval boundary, so the model stops retrying instead of burning the
	// context on denied calls.
	maxConsecutiveDenials = 3
	maxTurnDenials        = 20
)

// Mode selects how the agent treats tool calls that can change the workspace.
//
//   - ModeSmart is the default: autonomy inside a boundary. It runs read-only
//     tools, agent coordination, delegation, edits and writes inside the
//     workspace and simple allow-listed bash commands without asking. It asks
//     for anything that crosses the workspace boundary, for commands it cannot
//     parse, and for unknown tools.
//   - ModeNormal is manual mode: it asks before every mutating, delegating or
//     unknown tool and allows read-only tools. It stays available for sensitive
//     work and keeps the old prompt-heavy behavior.
//   - ModePlan refuses mutating, delegating and kernel state-changing tools and
//     tells the model to present a plan instead. Read-only tools still run.
//   - ModeAuto runs every tool without asking.
//
// A child agent applies the same policy. When it needs approval but has no
// interactive UI, it gets a denial that tells it to choose a safer alternative
// or report back to its parent.
type Mode string

const (
	ModeSmart  Mode = "smart"
	ModeNormal Mode = "normal"
	ModePlan   Mode = "plan"
	ModeAuto   Mode = "auto"
)

// ParseMode converts a command-palette or config value; unknown values report
// false. The empty value means the default smart mode.
func ParseMode(value string) (Mode, bool) {
	switch Mode(value) {
	case "":
		return ModeSmart, true
	case ModeSmart, ModeNormal, ModePlan, ModeAuto:
		return Mode(value), true
	}
	return ModeSmart, false
}

func normalizeMode(mode Mode) Mode {
	switch mode {
	case ModeNormal, ModePlan, ModeAuto, ModeSmart:
		return mode
	default:
		return ModeSmart
	}
}

// ToolClass groups tools by the risk of running them.
type ToolClass int

const (
	// ToolClassOther is a custom or unknown tool. The policy asks before running
	// one and never treats it as safe by default.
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

// ClassOf reports the risk class of a local or kernel tool. Classification is
// by tool name, so an unknown custom tool is ToolClassOther and the policy
// asks before running it rather than silently allowing it.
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

// ApprovalRequest describes one tool call that needs a user decision. Class and
// Risk overlap so older UIs can keep reading Class; Risk, Reversible and Reason
// explain why the policy asked, and Pattern is the scoped grant that AllowAlways
// would create.
type ApprovalRequest struct {
	CallID     string
	Tool       string
	Label      string
	Arguments  json.RawMessage
	Class      ToolClass
	Risk       Risk
	Pattern    string
	Reversible bool
	Reason     string
	Preview    string
}

// Approvals asks the user whether a tool call may run. A returned error, a
// cancelled context, a timeout and an invalid decision all mean Deny.
//
// Request runs on its own goroutine and must respect ctx. Implementations may
// answer immediately or block until the user chooses. A TUI that renders its own
// modal can leave Approvals nil, listen for EventApprovalRequested and answer
// through Agent.Decide/Resolve; leaving Approvals nil and never answering blocks
// the turn until Options.ApprovalTimeout expires, which defaults to ten minutes.
type Approvals interface {
	Request(ctx context.Context, req ApprovalRequest) (Decision, error)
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
// Switching to smart or normal leaves them for the user.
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
	case ModeSmart, ModeNormal:
	}
}

// SetApprovals replaces the approval handler. Pass nil to rely solely on events
// and Agent.Decide, as the TUI does.
func (a *Agent) SetApprovals(approvals Approvals) {
	a.mu.Lock()
	a.approvals = approvals
	a.mu.Unlock()
}

// SetAlwaysAllowed adds a tool-wide grant for the rest of the agent's life. It
// is not persisted. Prefer the scoped grants produced by AllowAlways, or
// SetGrants when a UI wants to edit the grant list directly.
//
// Deprecated: a tool-wide grant bypasses the smart policy for that tool,
// including its boundary checks. Use it only as a manual escape hatch.
func (a *Agent) SetAlwaysAllowed(tool string, class ToolClass) {
	a.addGrant(Grant{Tool: tool, Class: class, Created: time.Now()})
}

// Grants lists the standing approvals in the order they were created.
func (a *Agent) Grants() []Grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneGrants(a.grants)
}

// SetGrants replaces the standing approvals, for example after loading them
// from a settings UI. The agent only keeps them in memory.
func (a *Agent) SetGrants(grants []Grant) {
	a.mu.Lock()
	a.grants = cloneGrants(grants)
	a.mu.Unlock()
}

// RevokeGrant removes a grant with the same tool and pattern and reports
// whether one was removed.
func (a *Agent) RevokeGrant(grant Grant) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, existing := range a.grants {
		if grantsAreEqual(existing, grant) {
			a.grants = slices.Delete(a.grants, i, i+1)
			return true
		}
	}
	return false
}

// ClearGrants removes every standing approval.
func (a *Agent) ClearGrants() {
	a.mu.Lock()
	a.grants = nil
	a.mu.Unlock()
}

func (a *Agent) addGrant(grant Grant) {
	a.mu.Lock()
	a.addGrantLocked(grant)
	a.mu.Unlock()
}

func (a *Agent) addGrantLocked(grant Grant) {
	if grant.Created.IsZero() {
		grant.Created = time.Now()
	}
	for i := range a.grants {
		if grantsAreEqual(a.grants[i], grant) {
			a.grants[i].Class = grant.Class
			return
		}
	}
	a.grants = append(a.grants, grant)
}

// grantIsScoped reports whether an automatic AllowAlways may be stored. A
// bash/edit/write call with no derivable pattern must never become a tool-wide
// grant by accident.
func grantIsScoped(grant Grant) bool {
	if grant.Tool == "" {
		return false
	}
	if grant.Pattern != "" {
		return true
	}
	switch grant.Tool {
	case "bash", "edit", "write":
		return false
	default:
		return true
	}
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
// called before local tools and before kernel tools, so plan mode and the smart
// boundary cannot leak changes through delegation.
//
// Approval failures are contained: a handler error, a timeout, an aborted turn
// and a child without an interactive UI all become a tool result for the model,
// never a stuck turn. Three consecutive denials or twenty denials in one turn
// pause further mutating calls and end that turn cleanly.
func (a *Agent) gate(ctx context.Context, call llm.Part) (tools.Result, bool) {
	a.mu.Lock()
	policy := a.policyLocked()
	paused, root, approvals := a.paused, a.root, a.approvals
	a.mu.Unlock()

	decision := policy.Decide(call)
	risk := decision.Risk
	if decision.Verdict == VerdictDeny {
		return planBlocked(call, risk.Class, a.toolbox.label(call)), true
	}
	if paused && risk.Class != ToolClassReadOnly {
		return pausedBlocked(call), true
	}
	if decision.Verdict == VerdictAllow {
		a.allowStreak()
		return tools.Result{}, false
	}

	// A child has no dialog of its own. Rather than hanging until the approval
	// timeout, tell it to choose a safer path or report back to its parent.
	// This is a policy boundary, not the user declining: it must not count
	// toward the denial brake, which exists to stop a model retrying decisions
	// the user already refused.
	if !root && approvals == nil {
		return childApprovalBlocked(call, a.toolbox.label(call)), true
	}
	answer, outcome := a.ask(ctx, call, policy, decision)
	switch {
	case outcome == approvalCancelled:
		return cancelledBlocked(call), true
	case outcome == approvalTimedOut:
		a.recordDenial()
		return timeoutBlocked(call), true
	case answer == AllowOnce || answer == AllowAlways:
		a.allowStreak()
		return tools.Result{}, false
	default:
		a.recordDenial()
		return deniedBlocked(call), true
	}
}

type approvalOutcome int

const (
	approvalAnswered approvalOutcome = iota
	approvalTimedOut
	approvalCancelled
)

// ask registers a pending request, emits its events and waits for a decision,
// a timeout or the end of the turn. Outcome tells the caller which happened.
func (a *Agent) ask(ctx context.Context, call llm.Part, policy Policy, decision PolicyDecision) (Decision, approvalOutcome) {
	grant := policy.GrantFor(call)
	request := ApprovalRequest{
		CallID: call.ID, Tool: call.Name, Label: a.toolbox.label(call),
		Arguments: slices.Clone(json.RawMessage(call.Arguments)),
		Class:     decision.Risk.Class, Risk: decision.Risk, Pattern: grant.Pattern,
		Reversible: decision.Risk.Reversible, Reason: decision.Reason,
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
	approvals, timeout := a.approvals, a.approvalTimeout
	if timeout <= 0 {
		timeout = defaultApprovalTimeout
	}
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
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var answer Decision
	var outcome approvalOutcome
	select {
	case answer = <-pending.decision:
		outcome = approvalAnswered
		if answer != AllowOnce && answer != AllowAlways {
			answer = Deny
		}
	case <-ctx.Done():
		answer, outcome = Deny, approvalCancelled
	case <-timer.C:
		answer, outcome = Deny, approvalTimedOut
	}
	a.mu.Lock()
	delete(a.pending, callID)
	a.pendingOrder = slices.DeleteFunc(a.pendingOrder, func(id string) bool { return id == callID })
	if answer == AllowAlways && grantIsScoped(grant) {
		a.addGrantLocked(grant)
	}
	a.mu.Unlock()
	a.observe(Event{
		Kind: EventApprovalResolved, Approval: &pending.request, Decision: answer,
		Cancelled: outcome == approvalCancelled, TimedOut: outcome == approvalTimedOut,
	})
	return answer, outcome
}

func (a *Agent) policyLocked() Policy {
	return Policy{Cwd: a.cwd, Mode: a.mode, Grants: cloneGrants(a.grants)}
}

// Policy returns the current policy snapshot for a TUI "why" panel or a policy
// test command. The returned grants are a copy.
func (a *Agent) Policy() Policy {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.policyLocked()
}

// Explain reports the risk and decision the current policy would apply to call,
// without running it or asking anyone.
func (a *Agent) Explain(call llm.Part) (Risk, PolicyDecision) {
	return a.Policy().Explain(call)
}

func (a *Agent) allowStreak() {
	a.mu.Lock()
	a.denials = 0
	a.mu.Unlock()
}

func (a *Agent) recordDenial() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.denials++
	a.denialsTurn++
	if a.denials >= maxConsecutiveDenials || a.denialsTurn >= maxTurnDenials {
		a.paused = true
	}
}

func (a *Agent) turnPaused() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.paused
}

func (a *Agent) resetDenialsLocked() {
	a.denials, a.denialsTurn, a.paused = 0, 0, false
}

func planBlocked(call llm.Part, class ToolClass, label string) tools.Result {
	action := call.Name
	if label != "" {
		action += " " + label
	}
	text := "plan mode: no changes were made; present a plan and ask the user to switch modes (alt+m).\n\n" +
		"attempted: " + action + " (" + class.String() + ")"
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

func timeoutBlocked(call llm.Part) tools.Result {
	return tools.Result{
		Text: "approval timed out; no changes were made: " + call.Name +
			" was not run. Ask the user how to proceed.",
		Summary: "timed out",
	}
}

func childApprovalBlocked(call llm.Part, label string) tools.Result {
	action := call.Name
	if label != "" {
		action += " " + label
	}
	return tools.Result{
		Text: "approval required by the parent/user for " + action +
			"; choose a safer alternative or report back.",
		Summary: "approval required",
	}
}

func pausedBlocked(call llm.Part) tools.Result {
	return tools.Result{
		Text: "paused after repeated denials; ask the user for direction. " +
			call.Name + " was not run.",
		Summary: "paused",
	}
}

// approvalPreview renders the proposed change without touching the workspace.
// Bash commands are shown in full up to 4 KiB so the user can read what will
// run, with an explicit truncation marker beyond that.
func approvalPreview(call llm.Part) string {
	raw := json.RawMessage(call.Arguments)
	switch call.Name {
	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(raw, &args) == nil && strings.TrimSpace(args.Command) != "" {
			return "$ " + commandPreview(strings.TrimSpace(args.Command))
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

const approvalCommandPreview = 4096

func commandPreview(command string) string {
	if len(command) <= approvalCommandPreview {
		return command
	}
	truncated := strings.ToValidUTF8(command[:approvalCommandPreview], "")
	return fmt.Sprintf("%s\n... (truncated; %d bytes total)", truncated, len(command))
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "..."
}
