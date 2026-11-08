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
	defaultApprovalTimeout = 10 * time.Minute
	maxConsecutiveDenials = 3
	maxTurnDenials        = 20
)

type Mode string

const (
	ModeSmart  Mode = "smart"
	ModeNormal Mode = "normal"
	ModePlan   Mode = "plan"
	ModeAuto   Mode = "auto"
)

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

type ToolClass int

const (
	ToolClassOther ToolClass = iota
	ToolClassReadOnly
	ToolClassMutating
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

type Decision int

const (
	Deny Decision = iota
	AllowOnce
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

type Approvals interface {
	Request(ctx context.Context, req ApprovalRequest) (Decision, error)
}

type pendingApproval struct {
	request  ApprovalRequest
	decision chan Decision
}

func (a *Agent) Mode() Mode {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mode
}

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

func (a *Agent) SetApprovals(approvals Approvals) {
	a.mu.Lock()
	a.approvals = approvals
	a.mu.Unlock()
}

func (a *Agent) SetAlwaysAllowed(tool string, class ToolClass) {
	a.addGrant(Grant{Tool: tool, Class: class, Created: time.Now()})
}

func (a *Agent) Grants() []Grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneGrants(a.grants)
}

func (a *Agent) SetGrants(grants []Grant) {
	a.mu.Lock()
	a.grants = cloneGrants(grants)
	a.mu.Unlock()
}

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

func (a *Agent) Decide(callID string, decision Decision) { a.Resolve(callID, decision) }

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

func (a *Agent) ask(ctx context.Context, call llm.Part, policy Policy, decision PolicyDecision) (Decision, approvalOutcome) {
	grant := policy.GrantFor(call)
	request := ApprovalRequest{
		CallID: call.ID, Tool: call.Name, Label: a.toolbox.label(call),
		Arguments: slices.Clone(json.RawMessage(call.Arguments)),
		Class:     decision.Risk.Class, Risk: decision.Risk, Pattern: grant.Pattern,
		Reversible: decision.Risk.Reversible, Reason: decision.Risk.Reason,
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

func (a *Agent) Policy() Policy {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.policyLocked()
}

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
