package kernel

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
)

type Tool struct {
	Name        string
	Label       string
	Description string
	Parameters  json.RawMessage

	run func(*Kernel, context.Context, *agent, Call) (string, error)
}

type Call struct {
	Tool      string
	Arguments json.RawMessage
	// Model and Thinking are what the calling agent uses now.
	Model    string
	Thinking string
	// ForkSessionFile is a copy of the caller's session, for subagent_fork.
	ForkSessionFile string
}

var tools = []Tool{
	{"subagent", "Start worker", instructions.Subagent, object(
		param{"name", "string", instructions.SubagentName, true},
		param{"prompt", "string", instructions.SubagentPrompt, true},
		param{"cwd", "string", instructions.SubagentCwd, false},
	), (*Kernel).subagent},
	{"subagent_fork", "Fork worker", instructions.SubagentFork, object(
		param{"name", "string", instructions.SubagentName, true},
		param{"prompt", "string", instructions.SubagentForkPrompt, true},
	), (*Kernel).subagentFork},
	{"send_message", "Send message", instructions.SendMessage, object(
		param{"agent", "string", instructions.SendMessageAgent, true},
		param{"message", "string", instructions.SendMessageText, true},
	), (*Kernel).sendMessage},
	{"wait_agent", "Wait", instructions.WaitAgent, object(
		param{"timeout_seconds", "number", instructions.WaitAgentTimeout, false},
	), (*Kernel).waitAgent},
	{"list_agents", "List workers", instructions.ListAgents, object(), (*Kernel).listAgents},
	{"interrupt_agent", "Interrupt worker", instructions.InterruptAgent, object(
		param{"agent", "string", instructions.InterruptAgentName, true},
	), (*Kernel).interruptAgent},
}

type param struct {
	name, kind, description string
	required                bool
}

func object(params ...param) json.RawMessage {
	properties, required := map[string]any{}, []string{}
	for _, p := range params {
		properties[p.name] = map[string]any{"type": p.kind, "description": p.description}
		if p.required {
			required = append(required, p.name)
		}
	}
	schema, err := json.Marshal(map[string]any{
		"type": "object", "properties": properties, "required": required, "additionalProperties": false,
	})
	if err != nil {
		panic(err)
	}
	return schema
}

// Tools lists what an agent may call. Agents at maxDepth cannot start workers.
func (k *Kernel) Tools(id string) ([]Tool, error) {
	a, err := k.agent(id)
	if err != nil {
		return nil, err
	}
	var allowed []Tool
	for _, tool := range tools {
		if strings.HasPrefix(tool.Name, "subagent") && a.depth >= k.opts.Config.MaxDepth {
			continue
		}
		allowed = append(allowed, tool)
	}
	return allowed, nil
}

// SessionDir is where forked sessions belong.
func (k *Kernel) SessionDir() string { return k.opts.SessionDir }

func (k *Kernel) CallTool(ctx context.Context, id string, call Call) (string, error) {
	a, err := k.agent(id)
	if err != nil {
		return "", err
	}
	for _, tool := range tools {
		if tool.Name == call.Tool {
			return tool.run(k, ctx, a, call)
		}
	}
	return "", fmt.Errorf("unknown tool %q", call.Tool)
}

type spawnArgs struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	Cwd    string `json:"cwd"`
}

func (k *Kernel) subagent(_ context.Context, caller *agent, call Call) (string, error) {
	var args spawnArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	cwd := caller.cwd
	if filepath.IsAbs(args.Cwd) {
		cwd = args.Cwd
	} else if args.Cwd != "" {
		cwd = filepath.Join(cwd, args.Cwd)
	}
	name, err := k.spawn(caller, args.Name, &agent{
		cwd:      cwd,
		model:    cmp.Or(k.opts.Config.Model, call.Model),
		thinking: cmp.Or(k.opts.Config.Thinking, call.Thinking),
	}, func(name string) string { return instructions.Task(name, caller.name, args.Prompt) })
	if err != nil {
		return "", err
	}
	return "Started " + name + ".", nil
}

func (k *Kernel) subagentFork(_ context.Context, caller *agent, call Call) (string, error) {
	var args spawnArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	if call.ForkSessionFile == "" {
		return "", errors.New("this conversation cannot be copied, because it is not saved yet")
	}
	name, err := k.spawn(caller, args.Name, &agent{
		cwd: caller.cwd, model: call.Model, thinking: call.Thinking, sessionFile: call.ForkSessionFile,
	}, func(name string) string { return instructions.ForkTask(name, caller.name, args.Prompt) })
	if err != nil {
		return "", err
	}
	return "Started " + name + ".", nil
}

func (k *Kernel) sendMessage(_ context.Context, caller *agent, call Call) (string, error) {
	var args struct {
		Agent   string `json:"agent"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	to := k.byName[args.Agent]
	switch to {
	case nil:
		return "", fmt.Errorf("no agent is named %q", args.Agent)
	case caller:
		return "", errors.New("you cannot message yourself")
	}
	k.deliver(to, instructions.Message(caller.name, args.Message))
	return "Sent to " + to.name + ".", nil
}

func (k *Kernel) listAgents(context.Context, *agent, Call) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.agents) == 1 {
		return "No workers.", nil
	}
	var lines []string
	for _, a := range k.agents[1:] {
		lines = append(lines, a.name+": "+string(a.status))
	}
	return strings.Join(lines, "\n"), nil
}

func (k *Kernel) interruptAgent(_ context.Context, caller *agent, call Call) (string, error) {
	var args struct {
		Agent string `json:"agent"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	k.mu.Lock()
	target := k.byName[args.Agent]
	idle := target != nil && target.status == Idle && len(target.inbox) == 0
	k.mu.Unlock()
	switch {
	case target == nil:
		return "", fmt.Errorf("no agent is named %q", args.Agent)
	case !below(target, caller):
		return "", fmt.Errorf("you did not start %s", target.name)
	case idle:
		return target.name + " is not running.", nil
	}
	k.interrupt(target)
	return "Interrupting " + target.name + ".", nil
}

func below(a, ancestor *agent) bool {
	for a = a.parent; a != nil; a = a.parent {
		if a == ancestor {
			return true
		}
	}
	return false
}

func (k *Kernel) waitAgent(ctx context.Context, a *agent, call Call) (string, error) {
	var args struct {
		TimeoutSeconds float64 `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	var timeout <-chan time.Time
	if args.TimeoutSeconds > 0 {
		timeout = time.After(time.Duration(args.TimeoutSeconds * float64(time.Second)))
	}

	k.mu.Lock()
	if a.waiting {
		k.mu.Unlock()
		return "", errors.New("you are already waiting")
	}
	a.waiting, a.woken = true, false
	k.mu.Unlock()
	defer k.update(func() {
		a.waiting = false
		a.signal()
	})
	if a != k.lead {
		// A worker that waits calls no model, so another one can run in the meantime.
		k.update(func() { a.status = Waiting })
		k.releaseSlot(a)
	}

	reason := k.awaitInbox(ctx, a, timeout)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a != k.lead && reason != wokenReason {
		if !k.acquireSlot(ctx, a) {
			return "", ctx.Err()
		}
		k.update(func() { a.status = Running })
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(a.inbox) > 0 {
		return a.takeInbox(), nil
	}
	return reason, nil
}

const wokenReason = "Stopped waiting."

// awaitInbox returns when the inbox has something, or says why it stopped waiting.
func (k *Kernel) awaitInbox(ctx context.Context, a *agent, timeout <-chan time.Time) string {
	for {
		k.mu.Lock()
		pending, woken, changed := len(a.inbox) > 0, a.woken, a.changed
		alone := a == k.lead && !k.anyBusy()
		k.mu.Unlock()
		switch {
		case woken:
			return wokenReason
		case pending:
			return ""
		case alone:
			return "No worker is running."
		}
		select {
		case <-changed:
		case <-timeout:
			return "Nothing arrived in time."
		case <-ctx.Done():
			return ""
		case <-k.ctx.Done():
			return wokenReason
		}
	}
}

// anyBusy must be called with k.mu held. A worker that only waits does not count: if the lead
// waited for it too, nobody would ever continue.
func (k *Kernel) anyBusy() bool {
	for _, a := range k.agents[1:] {
		if a.status == Queued || a.status == Running || len(a.inbox) > 0 {
			return true
		}
	}
	return false
}
