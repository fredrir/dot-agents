// Package pi runs pi in RPC mode as a child process.
package pi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	stopGrace  = 5 * time.Second
	stderrTail = 4000
)

type Spec struct {
	Command    []string
	Cwd        string
	SessionDir string
	// SessionFile is the session to continue. Without it, pi starts a new one and reports it.
	SessionFile string
	Name        string
	Model       string
	Thinking    string
	Env         []string
}

func (s Spec) args() []string {
	args := slices.Concat(s.Command[1:], []string{"--mode", "rpc", "--session-dir", s.SessionDir, "--name", s.Name})
	if s.SessionFile != "" {
		args = append(args, "--session", s.SessionFile)
	}
	if s.Model != "" {
		args = append(args, "--model", s.Model)
	}
	if s.Thinking != "" {
		args = append(args, "--thinking", s.Thinking)
	}
	return args
}

// Event is one of the types below.
type Event any

type (
	SessionFile struct{ Path string }
	// PromptAccepted says what became of the prompt: it started a run, was queued in the one in
	// progress, or was handled by an extension, in which case no run follows.
	PromptAccepted struct{ Disposition string }
	PromptRejected struct{ Reason string }
	// QueueCleared returns the prompts that an abort kept from the model.
	QueueCleared struct{ Prompts []string }
	// Started begins a run. Extensions can start one without a prompt.
	Started     struct{}
	ToolStarted struct{ Name string }
	ToolEnded   struct{}
	Reply       struct {
		Text         string
		StopReason   string
		Error        string
		InputTokens  int64
		OutputTokens int64
	}
	// Settled ends a run: pi will not continue on its own.
	Settled struct{ Aborted bool }
	// Exited is the last event.
	Exited struct{ Reason string }
)

type Process struct {
	cmd    *exec.Cmd
	events chan Event
	exited chan struct{}

	mu    sync.Mutex
	stdin io.WriteCloser
}

func Start(spec Spec) (*Process, error) {
	cmd := exec.Command(spec.Command[0], spec.args()...)
	cmd.Dir = spec.Cwd
	cmd.Env = append(os.Environ(), spec.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, output := io.Pipe()
	stderr := &tail{}
	cmd.Stdout, cmd.Stderr = output, stderr
	// Commands that a worker left running in the background can hold these open after pi exits.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &Process{cmd: cmd, events: make(chan Event, 64), exited: make(chan struct{}), stdin: stdin}
	if spec.SessionFile == "" {
		p.send(map[string]any{"type": "get_state"})
	}
	read := make(chan struct{})
	go func() {
		p.read(stdout)
		close(read)
	}()
	go func() {
		err := cmd.Wait()
		_ = output.Close()
		<-read
		reason := "pi exited"
		if err != nil {
			reason += ": " + err.Error()
		}
		if text := strings.TrimSpace(string(stderr.data)); text != "" {
			reason += "\n" + text
		}
		close(p.exited)
		p.events <- Exited{Reason: reason}
		close(p.events)
	}()
	return p, nil
}

func (p *Process) Events() <-chan Event { return p.events }

// Prompt starts a run, or steers the one in progress. Each call yields one PromptAccepted or
// PromptRejected.
func (p *Process) Prompt(text string) {
	p.send(map[string]any{"type": "prompt", "message": text, "streamingBehavior": "steer"})
}

// Abort ends the run in progress. It yields QueueCleared, and Settled once pi has stopped.
func (p *Process) Abort() {
	p.send(map[string]any{"type": "clear_queue"})
	p.send(map[string]any{"type": "abort"})
}

// Stop ends the process, waits for it and discards the events that are left.
func (p *Process) Stop() {
	go func() {
		for range p.events {
		}
	}()
	p.mu.Lock()
	_ = p.stdin.Close()
	p.mu.Unlock()
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(stopGrace):
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.exited
	}
}

// send ignores write errors: they mean the process is gone, which Exited reports.
func (p *Process) send(command map[string]any) {
	line, err := json.Marshal(command)
	if err != nil {
		panic(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = p.stdin.Write(append(line, '\n'))
}

func (p *Process) read(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		p.handle(line)
		if err != nil {
			return
		}
	}
}

// Most of the stream is message_update deltas and full-history records. Skipping those by their
// prefix saves decoding them.
var skipped = [][]byte{
	[]byte(`{"type":"message_update"`), []byte(`{"type":"message_start"`), []byte(`{"type":"turn_end"`),
	[]byte(`{"type":"agent_end"`), []byte(`{"type":"tool_execution_update"`),
}

func (p *Process) handle(line []byte) {
	for _, prefix := range skipped {
		if bytes.HasPrefix(line, prefix) {
			return
		}
	}
	var record struct {
		Type     string `json:"type"`
		ID       string `json:"id"`
		Command  string `json:"command"`
		Success  bool   `json:"success"`
		Error    string `json:"error"`
		Method   string `json:"method"`
		ToolName string `json:"toolName"`
		Aborted  bool   `json:"aborted"`
		Data     struct {
			Disposition string   `json:"disposition"`
			SessionFile string   `json:"sessionFile"`
			Steering    []string `json:"steering"`
		} `json:"data"`
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &record) != nil {
		return
	}
	switch record.Type {
	case "response":
		switch {
		case record.Command == "prompt" && record.Success:
			p.events <- PromptAccepted{Disposition: record.Data.Disposition}
		case record.Command == "prompt":
			p.events <- PromptRejected{Reason: record.Error}
		case record.Command == "clear_queue" && len(record.Data.Steering) > 0:
			p.events <- QueueCleared{Prompts: record.Data.Steering}
		case record.Command == "get_state" && record.Data.SessionFile != "":
			p.events <- SessionFile{Path: record.Data.SessionFile}
		}
	case "extension_ui_request":
		// Nobody is there to answer a worker's dialog, and it blocks until it gets an answer.
		switch record.Method {
		case "select", "confirm", "input", "editor":
			go p.send(map[string]any{"type": "extension_ui_response", "id": record.ID, "cancelled": true})
		}
	case "agent_start":
		p.events <- Started{}
	case "tool_execution_start":
		p.events <- ToolStarted{Name: record.ToolName}
	case "tool_execution_end":
		p.events <- ToolEnded{}
	case "message_end":
		if reply, ok := parseReply(record.Message); ok {
			p.events <- reply
		}
	case "agent_settled":
		p.events <- Settled{Aborted: record.Aborted}
	}
}

func parseReply(raw json.RawMessage) (Reply, bool) {
	var role struct {
		Role string `json:"role"`
	}
	if json.Unmarshal(raw, &role) != nil || role.Role != "assistant" {
		return Reply{}, false
	}
	var message struct {
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
		Content      []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			Input     int64 `json:"input"`
			CacheRead int64 `json:"cacheRead"`
			Output    int64 `json:"output"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return Reply{StopReason: "error", Error: fmt.Sprintf("unreadable reply from pi: %v", err)}, true
	}
	var parts []string
	for _, block := range message.Content {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	return Reply{
		Text: strings.Join(parts, "\n"), StopReason: message.StopReason, Error: message.ErrorMessage,
		InputTokens: message.Usage.Input + message.Usage.CacheRead, OutputTokens: message.Usage.Output,
	}, true
}

// tail keeps the end of what is written to it.
type tail struct{ data []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if extra := len(t.data) - stderrTail; extra > 0 {
		t.data = t.data[extra:]
	}
	return len(p), nil
}
