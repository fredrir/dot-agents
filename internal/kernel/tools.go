package kernel

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type ToolCall struct {
	Caller          Caller
	CallID          string
	Name            string
	Arguments       json.RawMessage
	ForkSessionFile string
	Model           string
	Thinking        string
}

type ToolResult struct {
	Text       string
	Structured any
	IsError    bool
}

type handler func(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error)

func (k *Kernel) handlers() map[string]handler {
	return map[string]handler{
		protocol.ToolSubagent:       k.delegate(domain.ModeFresh),
		protocol.ToolSubagentFork:   k.delegate(domain.ModeFork),
		protocol.ToolSendMessage:    k.sendMessage,
		protocol.ToolWaitAgent:      k.waitAgent,
		protocol.ToolListAgents:     k.listAgents,
		protocol.ToolInterruptAgent: k.interruptAgent,
		protocol.ToolTaskCreate:     k.taskCreate,
		protocol.ToolTaskList:       k.taskList,
		protocol.ToolTaskGet:        k.taskGet,
		protocol.ToolTaskUpdate:     k.taskUpdate,
		protocol.ToolPin:            k.pin,
		protocol.ToolUnpin:          k.unpin,
		protocol.ToolAnswerDialog:   k.answerDialog,
	}
}

func (k *Kernel) CallTool(ctx context.Context, call ToolCall) (ToolResult, error) {
	if call.Caller.DialogID != 0 {
		return modelFacing(k.callAsResponder(ctx, call))
	}
	if err := k.checkLease(ctx, call.Caller); err != nil {
		return ToolResult{}, err
	}
	if blocked, ok := k.planBlocked(call); ok {
		return blocked, nil
	}
	run, ok := k.handlers()[call.Name]
	if !ok {
		return ToolResult{Text: instructions.Render("tool.unknown_quoted", map[string]any{"Name": call.Name}), IsError: true}, nil
	}
	caller, err := k.agent(ctx, call.Caller.AgentID)
	if err != nil {
		return ToolResult{}, err
	}
	result, err := run(ctx, caller, call)
	if err != nil {
		return modelFacing(result, err)
	}
	return k.capResult(caller.ID, call.Name, result), nil
}

func modelFacing(result ToolResult, err error) (ToolResult, error) {
	if err == nil {
		return result, nil
	}
	switch domain.CodeOf(err) {
	case "", domain.CodeStaleLease, domain.CodeFenced:
		return ToolResult{}, err
	default:
		return ToolResult{Text: err.Error(), IsError: true}, nil
	}
}

func (k *Kernel) capResult(agentID, tool string, result ToolResult) ToolResult {
	capped, err := k.spill.Cap(agentID+"-"+tool, result.Text)
	if err != nil {
		k.log.Warn("spill tool result", "tool", tool, "err", err)
		return result
	}
	result.Text = capped.Text
	return result
}

func (k *Kernel) planBlocked(call ToolCall) (ToolResult, bool) {
	if k.Mode() != ModePlan {
		return ToolResult{}, false
	}
	class := agent.ClassOf(call.Name)
	if class == agent.ToolClassReadOnly {
		return ToolResult{}, false
	}
	text := instructions.Render("policy.plan_blocked", map[string]any{
		"Action": call.Name,
		"Class":  class.String(),
	})
	return ToolResult{Text: text}, true
}

func decode[T any](raw json.RawMessage) (T, error) {
	var args T
	if len(raw) == 0 {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, domain.Errorf(domain.CodeInvalidArgument, "%s",
			instructions.Render("error.kernel.invalid_arguments", map[string]any{"Err": err}))
	}
	return args, nil
}

func jsonText(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode result: %w", err)
	}
	return string(encoded), nil
}

func structured(value any) (ToolResult, error) {
	text, err := jsonText(value)
	if err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Text: text, Structured: value}, nil
}
