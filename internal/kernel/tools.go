package kernel

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/pi"
)

const longestWait = time.Hour

type Tool struct {
	Name        string
	Label       string
	Description string
	Parameters  json.RawMessage

	run func(*Kernel, context.Context, *agent, *Call) (string, error)
}

type Call struct {
	Tool            string
	Arguments       json.RawMessage
	Model           string
	Thinking        string
	ForkSessionFile string

	Tasks bool   // The caller follows the runs it starts as tasks.
	Task  string // Set to the task when the call started one.
}

var tools = []Tool{
	{"subagent", "Start worker", instructions.Subagent, object(
		param{"name", "string", instructions.SubagentName, true},
		param{"prompt", "string", instructions.SubagentPrompt, true},
		param{"cwd", "string", instructions.SubagentCwd, false},
		param{"model", "string", instructions.SubagentModel, false},
		param{"thinking", "string", instructions.SubagentThinking, false},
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
		param{"agents", "array", instructions.WaitAgentAgents, false},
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
		property := map[string]any{"type": p.kind, "description": p.description}
		if p.kind == "array" {
			property["items"] = map[string]any{"type": "string"}
		}
		properties[p.name] = property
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

func (k *Kernel) Tools(id string) ([]Tool, error) {
	a, err := k.agent(id)
	if err != nil {
		return nil, err
	}
	var allowed []Tool
	for _, tool := range tools {
		switch tool.Name {
		case "subagent", "subagent_fork", "interrupt_agent":
			if a.depth >= k.opts.Config.MaxDepth {
				continue
			}
		}
		if tool.Name == "subagent" {
			tool.Parameters = withModelDescription(tool.Parameters, k.modelDescription())
		}
		allowed = append(allowed, tool)
	}
	return allowed, nil
}

func (k *Kernel) SessionDir() string { return k.opts.SessionDir }

func (k *Kernel) CallTool(ctx context.Context, id string, call *Call) (string, error) {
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
	Name     string `json:"name"`
	Prompt   string `json:"prompt"`
	Cwd      string `json:"cwd"`
	Model    string `json:"model"`
	Thinking string `json:"thinking"`
}

func (k *Kernel) Models() []string {
	k.modelsM.Lock()
	defer k.modelsM.Unlock()
	if k.models != nil {
		return k.models
	}
	dir := k.opts.Cwd
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		dir = ""
	}
	models, err := pi.Models(context.Background(), k.opts.Pi, dir)
	if err != nil {
		return nil
	}
	k.models = models
	return k.models
}

func (k *Kernel) modelDescription() string {
	models := k.Models()
	if len(models) == 0 {
		return instructions.SubagentModel
	}
	return instructions.SubagentModel + " " + instructions.Fill(instructions.ModelsAvailable, "models", strings.Join(models, ", "))
}

func (k *Kernel) findError(name string, err error) error {
	if errors.Is(err, errTaken) {
		return err
	}
	for _, model := range k.Models() {
		_, id, _ := strings.Cut(model, "/")
		if model == name || id == name {
			return fmt.Errorf("%w: %s", err, instructions.Fill(instructions.ModelNotAgent, "model", model))
		}
	}
	return err
}

func withModelDescription(schema json.RawMessage, description string) json.RawMessage {
	var parsed map[string]any
	if json.Unmarshal(schema, &parsed) != nil {
		return schema
	}
	props, ok := parsed["properties"].(map[string]any)
	if !ok {
		return schema
	}
	model, ok := props["model"].(map[string]any)
	if !ok {
		return schema
	}
	model["description"] = description
	out, err := json.Marshal(parsed)
	if err != nil {
		return schema
	}
	return out
}

func (k *Kernel) subagent(_ context.Context, caller *agent, call *Call) (string, error) {
	var args spawnArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	cwd := caller.Cwd
	if filepath.IsAbs(args.Cwd) {
		cwd = args.Cwd
	} else if args.Cwd != "" {
		cwd = filepath.Join(cwd, args.Cwd)
	}
	worker := &agent{job: job{
		Cwd:      cwd,
		Model:    cmp.Or(args.Model, k.opts.Config.Model, call.Model),
		Thinking: cmp.Or(args.Thinking, k.opts.Config.Thinking, call.Thinking),
	}}
	if call.Tasks {
		worker.task, call.Task = 1, taskID(args.Name, 1)
	}
	name, err := k.spawn(caller, args.Name, worker, func(name string) string { return assignment(instructions.Task, name, caller, args.Prompt) })
	if err != nil {
		return "", err
	}
	if worker.Model != "" {
		return "Started " + name + " (" + worker.Model + ").", nil
	}
	return "Started " + name + ".", nil
}

func (k *Kernel) subagentFork(_ context.Context, caller *agent, call *Call) (string, error) {
	var args spawnArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	if call.ForkSessionFile == "" {
		return "", errors.New("this conversation cannot be copied, because it is not saved yet")
	}
	name, err := k.spawn(caller, args.Name, &agent{job: job{
		Cwd: caller.Cwd, Model: call.Model, Thinking: call.Thinking, SessionFile: call.ForkSessionFile,
	}}, func(name string) string { return assignment(instructions.ForkTask, name, caller, args.Prompt) })
	if err != nil {
		return "", err
	}
	return "Started " + name + ".", nil
}

func assignment(text, name string, parent *agent, prompt string) string {
	return instructions.Fill(text, "name", name, "parent", parent.Name) + "\n\n" + prompt
}

func (k *Kernel) sendMessage(_ context.Context, caller *agent, call *Call) (string, error) {
	var args struct {
		Agent   string `json:"agent"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	k.mu.Lock()
	to, err := k.find(args.Agent)
	if err != nil {
		k.mu.Unlock()
		return "", k.findError(args.Agent, err)
	}
	defer k.mu.Unlock()
	if to == caller {
		return "", errors.New("you cannot message yourself")
	}
	to.held = false
	run := to.Run
	k.deliver(to, Message{
		From: caller.Name, Text: instructions.Fill(instructions.Message, "name", caller.Name) + "\n\n" + args.Message,
	})
	if to.Run != run && call.Tasks {
		to.task, call.Task = to.Run, taskID(to.Name, to.Run)
	}
	return "Sent to " + to.Name + ".", nil
}

func (k *Kernel) listAgents(context.Context, *agent, *Call) (string, error) {
	k.mu.Lock()
	lines := make([]string, 0, len(k.agents))
	for _, a := range k.agents[1:] {
		line := a.Name + ": " + string(a.Status)
		if a.Model != "" {
			line += " (" + a.Model + ")"
		}
		lines = append(lines, line)
	}
	k.mu.Unlock()
	for _, name := range k.stopped() {
		lines = append(lines, instructions.Fill(instructions.Elsewhere, "name", name))
	}
	if len(lines) == 0 {
		return "No workers.", nil
	}
	return strings.Join(lines, "\n"), nil
}

func (k *Kernel) interruptAgent(_ context.Context, caller *agent, call *Call) (string, error) {
	var args struct {
		Agent string `json:"agent"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	k.mu.Lock()
	target, err := k.find(args.Agent)
	if err != nil {
		k.mu.Unlock()
		return "", k.findError(args.Agent, err)
	}
	defer k.mu.Unlock()
	if !below(target, caller) {
		return "", fmt.Errorf("you did not start %s", target.Name)
	}
	names := k.interrupt(target)
	if len(names) == 0 {
		return target.Name + " is not running.", nil
	}
	return "Interrupting " + strings.Join(names, ", ") + ".", nil
}

func (k *Kernel) waitAgent(ctx context.Context, a *agent, call *Call) (string, error) {
	var args struct {
		Agents []string `json:"agents"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", err
	}
	agents, err := k.findAll(a, args.Agents)
	if err != nil {
		return "", err
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	if a.waiting {
		return "", errors.New("you are already waiting")
	}
	a.waiting, a.woken = true, false
	defer func() {
		a.waiting = false
		k.signal()
	}()
	before := a.Status
	a.Status = Waiting
	k.releaseSlot(a)
	k.signal()
	reason := k.awaitMessage(ctx, a, agents)
	for a != k.lead && !a.interrupted && !a.hasSlot && ctx.Err() == nil && k.ctx.Err() == nil {
		k.requestSlot(a)
		if !a.hasSlot {
			a.Status = Queued
			k.sleep(ctx, nil)
		}
	}
	if a.Status != Idle {
		a.Status = before
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(a.Inbox) > 0 && !a.interrupted {
		for _, message := range a.Inbox {
			if from := k.byName[message.From]; a == k.lead && from != nil && message.Run > 0 {
				from.read = message.Run
			}
		}
		return strings.TrimSpace(a.takeInbox() + "\n\n" + reason), nil
	}
	return reason, nil
}

func (k *Kernel) findAll(caller *agent, names []string) ([]*agent, error) {
	agents := make([]*agent, len(names))
	for i, name := range names {
		k.mu.Lock()
		found, err := k.find(name)
		k.mu.Unlock()
		if err != nil {
			return nil, k.findError(name, err)
		}
		if found == caller {
			return nil, errors.New("you cannot wait for yourself")
		}
		agents[i] = found
	}
	return agents, nil
}

func (k *Kernel) awaitMessage(ctx context.Context, a *agent, agents []*agent) string {
	timeout, late := time.After(longestWait), false
	wakes := func(message Message) bool { return len(agents) == 0 || message.Urgent() }
	for {
		switch {
		case slices.ContainsFunc(a.Inbox, wakes) || a.woken || a.interrupted || ctx.Err() != nil || k.ctx.Err() != nil:
			return ""
		case len(agents) > 0 && !slices.ContainsFunc(agents, (*agent).busy):
			if len(a.Inbox) > 0 {
				return ""
			}
			return instructions.NotWorking
		case !k.othersBusy(a):
			return instructions.NobodyWorking
		case late:
			var names []string
			for _, other := range k.agents {
				if other != a && other.busy() && (len(agents) == 0 || slices.Contains(agents, other)) {
					names = append(names, other.Name)
				}
			}
			return instructions.Fill(instructions.StillWorking, "names", strings.Join(names, ", "))
		}
		late = k.sleep(ctx, timeout)
	}
}
