package mcp

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/kernel"
)

const (
	version       = "2026-07-28"
	tasks         = "io.modelcontextprotocol/tasks"
	pollInterval  = 2 * time.Second
	progressEvery = 5 * time.Second

	parseError        = -32700
	methodNotFound    = -32601
	invalidParams     = -32602
	missingCapability = -32021
	wrongVersion      = -32022
)

// The versions that start with initialize, newest first.
var older = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

var descriptions = map[string]string{
	"subagent":     instructions.SubagentMCP,
	"send_message": instructions.SendMessageMCP,
	"wait_agent":   instructions.WaitAgentMCP,
}

type object = map[string]any

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Name            string          `json:"name"`
		Arguments       json.RawMessage `json:"arguments"`
		TaskID          string          `json:"taskId"`
		RequestID       json.RawMessage `json:"requestId"`
		ProtocolVersion string          `json:"protocolVersion"`
		Meta            struct {
			ProgressToken json.RawMessage `json:"progressToken"`
			Version       string          `json:"io.modelcontextprotocol/protocolVersion"`
			Client        struct {
				Name string `json:"name"`
			} `json:"io.modelcontextprotocol/clientInfo"`
			Capabilities struct {
				Extensions map[string]json.RawMessage `json:"extensions"`
			} `json:"io.modelcontextprotocol/clientCapabilities"`
		} `json:"_meta"`
	} `json:"params"`
}

type server struct {
	kernel *kernel.Kernel
	handle func(ctx context.Context, req request) error

	mu    sync.Mutex
	out   io.Writer
	calls map[string]context.CancelFunc
}

func Serve(k *kernel.Kernel, in io.Reader, out io.Writer) error {
	s := &server{kernel: k, out: out, calls: map[string]context.CancelFunc{}}
	s.handle = s.lead
	return s.read(in)
}

func (s *server) read(in io.Reader) error {
	reader := bufio.NewReader(in)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			s.receive(line)
		}
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func (s *server) receive(line []byte) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		_ = s.fail(req, parseError, err.Error(), nil)
		return
	}
	if req.Method == "notifications/cancelled" {
		s.end(req.Params.RequestID)
	}
	if req.ID == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.calls[string(req.ID)] = cancel
	s.mu.Unlock()
	go func() {
		defer s.end(req.ID)
		_ = s.handle(ctx, req)
	}()
}

func (s *server) end(id json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.calls[string(id)]; cancel != nil {
		cancel()
		delete(s.calls, string(id))
	}
}

func (s *server) lead(ctx context.Context, req request) error {
	if asked := req.Params.Meta.Version; asked != "" && asked != version {
		return s.fail(req, wrongVersion, "Unsupported protocol version", object{"supported": []string{version}, "requested": asked})
	}
	if strings.HasPrefix(req.Method, "tasks/") && !takesTasks(req) {
		return s.fail(req, missingCapability, "Missing required client capability", object{
			"requiredCapabilities": object{"extensions": object{tasks: object{}}},
		})
	}
	capabilities := object{"tools": object{}}
	switch req.Method {
	case "initialize":
		return s.initialize(req, capabilities, instructions.MCP)
	case "server/discover":
		capabilities["extensions"] = object{tasks: object{}}
		return s.reply(req, object{
			"supportedVersions": []string{version}, "capabilities": capabilities, "instructions": instructions.MCP,
			"ttlMs": 0, "cacheScope": "private",
		})
	case "ping":
		return s.reply(req, object{})
	case "tools/list":
		return s.list(req)
	case "tools/call":
		return s.call(ctx, req)
	case "tasks/get":
		err := s.kernel.Task(req.Params.TaskID, func(task kernel.Task) error { return s.reply(req, state(req.Params.TaskID, task)) })
		if err != nil {
			return s.fail(req, invalidParams, err.Error(), nil)
		}
		return nil
	case "tasks/cancel":
		if err := s.kernel.CancelTask(req.Params.TaskID); err != nil {
			return s.fail(req, invalidParams, err.Error(), nil)
		}
		return s.reply(req, object{})
	case "tasks/update":
		return s.reply(req, object{})
	default:
		return s.fail(req, methodNotFound, "Method not found: "+req.Method, nil)
	}
}

func (s *server) initialize(req request, capabilities object, text string) error {
	agreed := older[0]
	if slices.Contains(older, req.Params.ProtocolVersion) {
		agreed = req.Params.ProtocolVersion
	}
	return s.reply(req, object{
		"protocolVersion": agreed, "capabilities": capabilities, "serverInfo": serverInfo, "instructions": text,
	})
}

func (s *server) list(req request) error {
	table, err := s.kernel.Tools(s.kernel.LeadID())
	if err != nil {
		return err
	}
	var listed []object
	for _, tool := range table {
		if tool.Name == "subagent_fork" {
			continue
		}
		listed = append(listed, object{
			"name": tool.Name, "title": tool.Label, "inputSchema": tool.Parameters,
			"description": cmp.Or(descriptions[tool.Name], tool.Description),
		})
	}
	return s.reply(req, object{"tools": listed, "ttlMs": 0, "cacheScope": "private"})
}

func (s *server) call(ctx context.Context, req request) error {
	call := kernel.Call{
		Tool: req.Params.Name, Arguments: req.Params.Arguments,
		// Codex takes tasks too, but waits for them inside the call, so its workers would run one at a time.
		Tasks: takesTasks(req) && req.Params.Meta.Client.Name == "claude-code",
	}
	if call.Arguments == nil {
		call.Arguments = json.RawMessage("{}")
	}
	stop := s.progress(req.Params.Meta.ProgressToken)
	text, err := s.kernel.CallTool(ctx, s.kernel.LeadID(), &call)
	stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return s.reply(req, answer(err.Error(), true))
	}
	if call.Task != "" {
		result := state(call.Task, kernel.Task{Working: true, Text: text, Started: time.Now(), Updated: time.Now()})
		result["resultType"] = "task"
		return s.reply(req, result)
	}
	return s.reply(req, answer(text, false))
}

func takesTasks(req request) bool {
	_, ok := req.Params.Meta.Capabilities.Extensions[tasks]
	return ok
}

func answer(text string, failed bool) object {
	return object{"content": []object{{"type": "text", "text": text}}, "isError": failed}
}

func state(id string, task kernel.Task) object {
	state := object{
		"taskId": id, "createdAt": task.Started.UTC(), "lastUpdatedAt": task.Updated.UTC(),
		"ttlMs": nil, "pollIntervalMs": pollInterval.Milliseconds(),
	}
	if task.Working {
		state["status"], state["statusMessage"] = "working", task.Text
	} else {
		state["status"], state["result"] = "completed", answer(task.Text, task.Failed)
	}
	return state
}

func (s *server) progress(token json.RawMessage) (stop func()) {
	if token == nil {
		return func() {}
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(progressEvery)
		defer ticker.Stop()
		for n := 1; ; n++ {
			select {
			case <-quit:
				return
			case <-ticker.C:
				_ = s.write(object{"method": "notifications/progress", "params": object{
					"progressToken": token, "progress": n, "message": s.kernel.Progress(),
				}})
			}
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}

var serverInfo = object{"name": "dot-agents", "version": "1.0.0"}

func (s *server) reply(req request, result object) error {
	if result["resultType"] == nil {
		result["resultType"] = "complete"
	}
	result["_meta"] = object{"io.modelcontextprotocol/serverInfo": serverInfo}
	return s.write(object{"id": req.ID, "result": result})
}

func (s *server) fail(req request, code int, message string, data any) error {
	problem := object{"code": code, "message": message}
	if data != nil {
		problem["data"] = data
	}
	return s.write(object{"id": req.ID, "error": problem})
}

func (s *server) write(message object) error {
	message["jsonrpc"] = "2.0"
	line, err := json.Marshal(message)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.out.Write(append(line, '\n'))
	return err
}
