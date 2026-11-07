package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/runtime/subprocess"
)

const (
	eventBuffer    = 1024
	toolLabelChars = 60
)

// Runtime starts native agent processes; Init builds the first stdin record, which carries resolved credentials.
type Runtime struct {
	Command string
	Args    []string
	Init    func(ctx context.Context, spec runtime.Spec) (json.RawMessage, error)
}

type process struct {
	proc   *subprocess.Proc
	events chan runtime.Event
}

func (r Runtime) Start(ctx context.Context, spec runtime.Spec) (runtime.Process, error) {
	if info, err := os.Stat(spec.Cwd); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("cwd not found: %s", spec.Cwd)
	}
	var init json.RawMessage
	if r.Init != nil {
		var err error
		if init, err = r.Init(ctx, spec); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(r.Command, append(append([]string{}, r.Args...), Args(spec)...)...)
	cmd.Dir = spec.Cwd
	cmd.Env = append(os.Environ(), spec.Env...)
	p := &process{events: make(chan runtime.Event, eventBuffer)}
	proc, err := subprocess.Start(cmd, p.handle)
	if err != nil {
		return nil, err
	}
	p.proc = proc
	go p.wait()
	commands := []Command{{Type: CommandInit, Init: init}}
	if spec.Prompt != "" {
		commands = append(commands, Command{Type: CommandPrompt, Text: spec.Prompt})
	}
	for _, command := range commands {
		if err := proc.Send(command); err != nil {
			return nil, errors.Join(err, proc.Stop(context.WithoutCancel(ctx)))
		}
	}
	return p, nil
}

func Args(spec runtime.Spec) []string {
	var args []string
	switch {
	case spec.SessionFile != "":
		args = append(args, FlagSession, spec.SessionFile)
	case spec.SessionID != "":
		args = append(args, FlagSessionID, spec.SessionID)
	}
	if spec.Model != "" {
		args = append(args, FlagModel, spec.Model)
	}
	if spec.Thinking != "" {
		args = append(args, FlagThinking, spec.Thinking)
	}
	if spec.Mode != "" {
		args = append(args, FlagMode, spec.Mode)
	}
	return args
}

func (p *process) Events() <-chan runtime.Event { return p.events }

func (p *process) Abort() error { return p.proc.Send(Command{Type: CommandAbort}) }

// SetMode changes the child's execution mode before its next tool call.
func (p *process) SetMode(mode string) error {
	return p.proc.Send(Command{Type: CommandMode, Mode: mode})
}

// AnswerDialog is a no-op: native agents never open extension dialogs.
func (p *process) AnswerDialog(string, runtime.Answer) error { return nil }

func (p *process) Stop(ctx context.Context) error { return p.proc.Stop(ctx) }

func (p *process) wait() {
	<-p.proc.Exited()
	stderr, err := p.proc.Result()
	p.events <- runtime.Event{Kind: runtime.EventExited, Err: err, Stderr: stderr}
	close(p.events)
}

func (p *process) handle(line []byte) {
	var event Event
	if json.Unmarshal(line, &event) != nil {
		return
	}
	if converted, ok := convert(event); ok {
		p.events <- converted
	}
}

func convert(event Event) (runtime.Event, bool) {
	switch event.Type {
	case EventSession:
		return runtime.Event{Kind: runtime.EventSession, SessionFile: event.Session}, true
	case EventRunStarted:
		return runtime.Event{Kind: runtime.EventRunStarted}, true
	case EventToolStarted:
		return runtime.Event{
			Kind: runtime.EventToolStarted, ToolCallID: event.ToolCallID, ToolName: event.ToolName,
			ToolLabel: toolLabel(event.ToolName, event.ToolLabel), ToolArgs: event.ToolArgs,
		}, true
	case EventToolEnded:
		return runtime.Event{Kind: runtime.EventToolEnded, ToolCallID: event.ToolCallID, ToolName: event.ToolName}, true
	case EventAssistant:
		return runtime.Event{
			Kind: runtime.EventAssistant, Text: event.Text, StopReason: event.StopReason, ErrorMessage: event.Error,
		}, true
	case EventSettled:
		return runtime.Event{Kind: runtime.EventSettled, Aborted: event.Aborted}, true
	case EventRejected:
		return runtime.Event{Kind: runtime.EventPromptRejected, ErrorMessage: event.Error}, true
	default:
		return runtime.Event{}, false
	}
}

func toolLabel(name, subject string) string {
	label := name
	if subject != "" {
		label = name + ": " + subject
	}
	runes := []rune(label)
	if len(runes) > toolLabelChars {
		return string(runes[:toolLabelChars-1]) + "…"
	}
	return label
}
