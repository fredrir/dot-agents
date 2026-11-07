package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/tools"
)

const notTimedOut = `{"timedOut":false}`

var kernelSubjects = map[string][]string{
	protocol.ToolSubagent:       {"description", "name"},
	protocol.ToolSubagentFork:   {"description", "name"},
	protocol.ToolSendMessage:    {"agent"},
	protocol.ToolInterruptAgent: {"agent"},
	protocol.ToolTaskCreate:     {"subject"},
	protocol.ToolTaskGet:        {"id"},
	protocol.ToolTaskUpdate:     {"id", "action"},
	protocol.ToolPin:            {"text"},
}

type toolbox struct {
	local  map[string]tools.Tool
	kernel map[string]KernelTool
	specs  []llm.ToolSpec
}

func newToolbox(local []tools.Tool, kernel []KernelTool) toolbox {
	box := toolbox{local: map[string]tools.Tool{}, kernel: map[string]KernelTool{}}
	for _, tool := range local {
		spec := tool.Spec()
		box.local[spec.Name] = tool
		box.specs = append(box.specs, spec)
	}
	for _, tool := range kernel {
		if _, taken := box.local[tool.Spec.Name]; taken {
			continue
		}
		box.kernel[tool.Spec.Name] = tool
		box.specs = append(box.specs, tool.Spec)
	}
	return box
}

func (t toolbox) label(call llm.Part) string {
	args := json.RawMessage(call.Arguments)
	if tool, ok := t.local[call.Name]; ok {
		return tool.Label(args)
	}
	var values map[string]any
	if json.Unmarshal(args, &values) != nil {
		return ""
	}
	var subject []string
	for _, key := range kernelSubjects[call.Name] {
		if value, ok := values[key]; ok && value != nil {
			subject = append(subject, strings.Join(strings.Fields(strings.TrimSpace(jsonString(value))), " "))
		}
	}
	return strings.Join(subject, "  ")
}

func jsonString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func (a *Agent) execute(ctx context.Context, call llm.Part) (llm.Message, error) {
	if tool, ok := a.toolbox.local[call.Name]; ok {
		if result, gated := a.gate(ctx, call); gated {
			return llm.ToolResult(call, result.Text, result.Summary, result.IsError), nil
		}
		a.snapshot(call)
		result := tool.Run(ctx, json.RawMessage(call.Arguments))
		return llm.ToolResult(call, result.Text, result.Summary, result.IsError), nil
	}
	kernelTool, ok := a.toolbox.kernel[call.Name]
	if !ok {
		return llm.ToolResult(call, "unknown tool "+call.Name, "unknown tool", true), nil
	}
	if result, gated := a.gate(ctx, call); gated {
		return llm.ToolResult(call, result.Text, result.Summary, result.IsError), nil
	}
	result, err := a.callKernel(ctx, call, kernelTool)
	if err != nil {
		return kernelFailure(ctx, call, err)
	}
	return llm.ToolResult(call, result.Text, result.Summary, result.IsError), nil
}

// kernelFailure shows the model a failed kernel call as a tool error, except a lost lease, which stops the agent.
func kernelFailure(ctx context.Context, call llm.Part, err error) (llm.Message, error) {
	switch {
	case errors.Is(err, ErrLost):
		return llm.Message{}, err
	case stopped(ctx):
		return llm.ToolResult(call, abortedResult, "aborted", true), nil
	default:
		return llm.ToolResult(call, err.Error(), "failed", true), nil
	}
}

func (a *Agent) callKernel(ctx context.Context, call llm.Part, tool KernelTool) (tools.Result, error) {
	a.mu.Lock()
	model, thinking, typed, waiting := a.model.Ref, a.thinking, a.typed, hasTyped(a.queue)
	a.mu.Unlock()
	request := ToolCall{
		ID: call.ID, Name: call.Name, Arguments: json.RawMessage(call.Arguments), Model: model, Thinking: thinking,
	}
	if tool.ForkSnapshot {
		session, err := a.fork(ctx, call.ID)
		if err != nil {
			return tools.Result{}, err
		}
		request.ForkSession = session
	}
	if call.Name != protocol.ToolWaitAgent {
		return a.host.CallTool(ctx, request)
	}
	if waiting {
		return tools.Result{Text: notTimedOut}, nil
	}
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-typed:
			cancel()
		case <-waitCtx.Done():
		}
	}()
	result, err := a.host.CallTool(waitCtx, request)
	if err != nil && waitCtx.Err() != nil && ctx.Err() == nil {
		return tools.Result{Text: notTimedOut}, nil
	}
	return result, err
}

func hasTyped(queue []llm.Message) bool {
	for _, message := range queue {
		if message.Origin == llm.OriginTyped {
			return true
		}
	}
	return false
}

// fork snapshots the completed turns, everything before the reply that made the call, into a new session.
func (a *Agent) fork(ctx context.Context, callID string) (string, error) {
	a.mu.Lock()
	cut := slices.IndexFunc(a.messages, func(message llm.Message) bool {
		return message.Role == llm.RoleAssistant && slices.ContainsFunc(message.Parts, func(part llm.Part) bool {
			return part.Kind == llm.PartToolCall && part.ID == callID
		})
	})
	if cut < 0 {
		cut = len(a.messages)
	}
	snapshot := slices.Clone(a.messages[:cut])
	a.mu.Unlock()
	session := uuid.Must(uuid.NewV7()).String()
	if err := a.host.AppendTranscript(ctx, session, snapshot...); err != nil {
		return "", err
	}
	return session, nil
}
