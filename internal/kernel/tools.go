package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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

// CallTool returns model-facing failures as error results and infrastructure failures as errors.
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
		return ToolResult{Text: fmt.Sprintf("unknown tool %q", call.Name), IsError: true}, nil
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

// planBlocked enforces plan mode in the kernel itself, so a pi child without a
// ModeSetter or a direct RPC caller cannot mutate state or delegate around the
// in-process agent policy. Read-only tools still run; unknown tools are denied.
func (k *Kernel) planBlocked(call ToolCall) (ToolResult, bool) {
	if k.Mode() != ModePlan {
		return ToolResult{}, false
	}
	class := agent.ClassOf(call.Name)
	if class == agent.ToolClassReadOnly {
		return ToolResult{}, false
	}
	text := "plan mode: no changes were made; present a plan and ask the user to switch modes (alt+m).\n\n" +
		"attempted: " + call.Name + " (" + class.String() + ")"
	if args := strings.TrimSpace(string(call.Arguments)); args != "" && args != "{}" {
		text += "\narguments: " + clipRunes(args, 600)
	}
	return ToolResult{Text: text}, true
}

func clipRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "..."
}

func decode[T any](raw json.RawMessage) (T, error) {
	var args T
	if len(raw) == 0 {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, domain.Errorf(domain.CodeInvalidArgument, "invalid arguments: %v", err)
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
