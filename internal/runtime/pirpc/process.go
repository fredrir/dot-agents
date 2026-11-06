package pirpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fredrir/dot-agents/internal/runtime"
)

const (
	stdoutBuffer   = 1 << 20
	eventBuffer    = 1024
	stderrTail     = 4000
	toolLabelChars = 60
	killGrace      = 3 * time.Second
)

var relevantTypes = map[string]bool{
	"response":             true,
	"extension_ui_request": true,
	"agent_start":          true,
	"message_end":          true,
	"tool_execution_start": true,
	"tool_execution_end":   true,
	"agent_settled":        true,
}

var dialogMethods = map[string]bool{"select": true, "confirm": true, "input": true, "editor": true}

var primaryArgs = []string{"command", "path", "file_path", "pattern", "url", "query", "agent", "prompt"}

type Runtime struct {
	Launcher Launcher
}

type process struct {
	cmd            *exec.Cmd
	events         chan runtime.Event
	forwardDialogs bool

	writeMu sync.Mutex
	stdin   io.WriteCloser

	stderrMu sync.Mutex
	stderr   []byte

	exited chan struct{}
}

func (r Runtime) Start(ctx context.Context, spec runtime.Spec) (runtime.Process, error) {
	if info, err := os.Stat(spec.Cwd); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("cwd not found: %s", spec.Cwd)
	}
	if err := os.MkdirAll(spec.SessionDir, 0o700); err != nil {
		return nil, fmt.Errorf("session dir: %w", err)
	}
	args := append(append([]string{}, r.Launcher.Args...), childArgs(spec)...)
	cmd := exec.Command(r.Launcher.Command, args...)
	cmd.Dir = spec.Cwd
	cmd.Env = append(os.Environ(), spec.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", r.Launcher.Command, err)
	}
	p := &process{
		cmd: cmd, stdin: stdin, events: make(chan runtime.Event, eventBuffer), exited: make(chan struct{}),
		forwardDialogs: spec.ForwardDialogs,
	}
	var readers sync.WaitGroup
	readers.Go(func() { p.readStdout(stdout) })
	readers.Go(func() { p.readStderr(stderr) })
	go p.wait(&readers)
	if spec.Prompt != "" {
		if err := p.send(map[string]any{"type": "prompt", "message": spec.Prompt}); err != nil {
			return nil, errors.Join(err, p.Stop(context.WithoutCancel(ctx)))
		}
	}
	if err := p.send(map[string]any{"type": "get_state"}); err != nil {
		return nil, errors.Join(err, p.Stop(context.WithoutCancel(ctx)))
	}
	return p, nil
}

func (p *process) Events() <-chan runtime.Event { return p.events }

func (p *process) Abort() error { return p.send(map[string]any{"type": "abort"}) }

func (p *process) AnswerDialog(requestID string, answer runtime.Answer) error {
	record := map[string]any{"type": "extension_ui_response", "id": requestID}
	switch {
	case answer.Cancelled:
		record["cancelled"] = true
	case answer.Confirmed != nil:
		record["confirmed"] = *answer.Confirmed
	case answer.Value != nil:
		record["value"] = *answer.Value
	default:
		record["cancelled"] = true
	}
	return p.send(record)
}

func (p *process) Stop(ctx context.Context) error {
	p.writeMu.Lock()
	closeErr := p.stdin.Close()
	p.writeMu.Unlock()
	select {
	case <-p.exited:
		return nil
	case <-ctx.Done():
	}
	p.signal(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(killGrace):
		p.signal(syscall.SIGKILL)
		<-p.exited
	}
	if closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
		return fmt.Errorf("close stdin: %w", closeErr)
	}
	return nil
}

func (p *process) signal(sig syscall.Signal) {
	if p.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, sig)
}

func (p *process) send(record map[string]any) error {
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode rpc command: %w", err)
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write rpc command: %w", err)
	}
	return nil
}

func (p *process) wait(readers *sync.WaitGroup) {
	readers.Wait()
	err := p.cmd.Wait()
	p.stderrMu.Lock()
	tail := strings.TrimSpace(string(p.stderr))
	p.stderrMu.Unlock()
	p.events <- runtime.Event{Kind: runtime.EventExited, Err: err, Stderr: tail}
	close(p.events)
	close(p.exited)
}

func (p *process) readStderr(stderr io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := stderr.Read(buf)
		if n > 0 {
			p.stderrMu.Lock()
			p.stderr = append(p.stderr, buf[:n]...)
			if len(p.stderr) > stderrTail {
				p.stderr = p.stderr[len(p.stderr)-stderrTail:]
			}
			p.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (p *process) readStdout(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, stdoutBuffer)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			p.handle(bytes.TrimRight(line, "\r\n"))
		}
		if err != nil {
			return
		}
	}
}

// peekType reads the leading "type" field without decoding, skipping the streaming deltas that dominate stdout.
func peekType(line []byte) (string, bool) {
	const prefix = `{"type":"`
	if !bytes.HasPrefix(line, []byte(prefix)) {
		return "", false
	}
	rest := line[len(prefix):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return "", false
	}
	return string(rest[:end]), true
}

type record struct {
	Type       string          `json:"type"`
	Command    string          `json:"command"`
	Success    bool            `json:"success"`
	Error      string          `json:"error"`
	Data       json.RawMessage `json:"data"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       map[string]any  `json:"args"`
	Aborted    bool            `json:"aborted"`
	Message    *message        `json:"message"`
}

type message struct {
	Role         string    `json:"role"`
	Content      []content `json:"content"`
	StopReason   string    `json:"stopReason"`
	ErrorMessage string    `json:"errorMessage"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (p *process) handle(line []byte) {
	kind, ok := peekType(line)
	if ok && !relevantTypes[kind] {
		return
	}
	if kind == "extension_ui_request" {
		p.onDialog(line)
		return
	}
	var rec record
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	switch rec.Type {
	case "response":
		p.onResponse(rec)
	case "agent_start":
		p.events <- runtime.Event{Kind: runtime.EventRunStarted}
	case "tool_execution_start":
		p.events <- runtime.Event{
			Kind: runtime.EventToolStarted, ToolCallID: rec.ToolCallID, ToolName: rec.ToolName,
			ToolLabel: toolLabel(rec.ToolName, rec.Args), ToolArgs: rec.Args,
		}
	case "tool_execution_end":
		p.events <- runtime.Event{Kind: runtime.EventToolEnded, ToolCallID: rec.ToolCallID, ToolName: rec.ToolName}
	case "message_end":
		if rec.Message != nil && rec.Message.Role == "assistant" {
			p.events <- runtime.Event{
				Kind: runtime.EventAssistant, Text: textOf(rec.Message),
				StopReason: rec.Message.StopReason, ErrorMessage: rec.Message.ErrorMessage,
			}
		}
	case "agent_settled":
		p.events <- runtime.Event{Kind: runtime.EventSettled, Aborted: rec.Aborted}
	}
}

type dialogRequest struct {
	ID          string   `json:"id"`
	Method      string   `json:"method"`
	Title       string   `json:"title"`
	Message     string   `json:"message"`
	Options     []string `json:"options"`
	Placeholder string   `json:"placeholder"`
	Prefill     string   `json:"prefill"`
	Timeout     int64    `json:"timeout"`
}

// onDialog forwards blocking dialogs to the kernel, or cancels them when this process must not ask anyone.
func (p *process) onDialog(line []byte) {
	var request dialogRequest
	if json.Unmarshal(line, &request) != nil || !dialogMethods[request.Method] {
		return
	}
	if !p.forwardDialogs {
		_ = p.AnswerDialog(request.ID, runtime.Answer{Cancelled: true})
		return
	}
	p.events <- runtime.Event{Kind: runtime.EventDialog, Dialog: &runtime.Dialog{
		RequestID: request.ID, Method: request.Method, Title: request.Title, Message: request.Message,
		Options: request.Options, Placeholder: request.Placeholder, Prefill: request.Prefill, TimeoutMS: request.Timeout,
	}}
}

func (p *process) onResponse(rec record) {
	switch {
	case rec.Command == "get_state" && rec.Success:
		var state struct {
			SessionFile string `json:"sessionFile"`
		}
		if json.Unmarshal(rec.Data, &state) == nil && state.SessionFile != "" {
			p.events <- runtime.Event{Kind: runtime.EventSession, SessionFile: state.SessionFile}
		}
	case rec.Command == "prompt" && !rec.Success:
		p.events <- runtime.Event{Kind: runtime.EventPromptRejected, ErrorMessage: cmpOr(rec.Error, "prompt rejected")}
	}
}

func textOf(msg *message) string {
	parts := make([]string, 0, len(msg.Content))
	for _, block := range msg.Content {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func toolLabel(name string, args map[string]any) string {
	label := name
	for _, key := range primaryArgs {
		if value, ok := args[key].(string); ok && value != "" {
			label = name + ": " + strings.Join(strings.Fields(value), " ")
			break
		}
	}
	runes := []rune(label)
	if len(runes) > toolLabelChars {
		return string(runes[:toolLabelChars-1]) + "…"
	}
	return label
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
