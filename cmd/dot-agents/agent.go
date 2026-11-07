package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/runtime/native"
	"github.com/fredrir/dot-agents/internal/tools"
)

type agentCmd struct {
	Session   string `help:"Session to continue."`
	SessionID string `name:"session-id" help:"Session to start."`
	Model     string `help:"Model reference."`
	Thinking  string `help:"Thinking level."`
	Mode      string `help:"Execution mode: smart, normal, plan or auto."`
}

func (c *agentCmd) Run(e env) error {
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	mode, valid := agent.ParseMode(c.Mode)
	if c.Mode != "" && !valid {
		logger.Warn("invalid execution mode, using smart", "mode", c.Mode)
	}
	commands := bufio.NewReaderSize(os.Stdin, 1<<20)
	catalog, err := readInit(commands)
	if err != nil {
		return err
	}
	epoch, err := strconv.ParseInt(os.Getenv(kernel.EnvEpoch), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid %s", kernel.EnvEpoch)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	session := c.Session
	if session == "" {
		session = c.SessionID
	}
	caller := client.Caller{AgentID: os.Getenv(kernel.EnvAgent), Epoch: epoch}
	member, attachment, err := client.AttachMember(ctx, client.Dial(os.Getenv(kernel.EnvSocket)), caller, client.Route{
		SessionFile: session, Cwd: cwd, Model: c.Model, Thinking: c.Thinking,
	})
	if err != nil {
		return err
	}
	out := &wire{encoder: json.NewEncoder(os.Stdout)}
	if err := out.send(native.Event{Type: native.EventSession, Session: session}); err != nil {
		return err
	}
	configDir := ""
	if path, err := config.DefaultPath(); err == nil {
		configDir = filepath.Dir(path)
	}
	child, err := agent.New(ctx, agent.Options{
		Host: member, Attachment: attachment, Models: catalog, Model: c.Model, Thinking: c.Thinking,
		Session: session, Cwd: cwd, ConfigDir: configDir, Logger: logger, Mode: mode,
		Tools:    tools.Core(tools.Workspace{Cwd: cwd, Spill: e.layout.Spill(caller.AgentID)}),
		Observer: out.relay,
	})
	if err != nil {
		return err
	}
	go func() {
		readCommands(commands, child, logger)
		cancel()
	}()
	err = child.Run(ctx)
	if errors.Is(err, agent.ErrLost) {
		return err
	}
	return out.failure()
}

func readInit(commands *bufio.Reader) (*models.Catalog, error) {
	line, err := commands.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("read init: %w", err)
	}
	var command native.Command
	if err := json.Unmarshal(line, &command); err != nil || command.Type != native.CommandInit {
		return nil, errors.New("first command must be init")
	}
	return models.FromInit(command.Init)
}

// readCommands applies kernel commands until stdin closes, which is the kernel's stop signal.
func readCommands(commands *bufio.Reader, child *agent.Agent, logger *slog.Logger) {
	for {
		line, err := commands.ReadBytes('\n')
		var command native.Command
		if len(line) > 0 && json.Unmarshal(line, &command) == nil {
			switch command.Type {
			case native.CommandPrompt:
				child.Submit(llm.UserText(llm.OriginTask, "", command.Text))
			case native.CommandAbort:
				child.Abort()
			case native.CommandMode:
				mode, ok := agent.ParseMode(command.Mode)
				if !ok {
					logger.Warn("invalid execution mode, using smart", "mode", command.Mode)
				}
				child.SetMode(mode)
			}
		}
		if err != nil {
			return
		}
	}
}

type wire struct {
	mu      sync.Mutex
	encoder *json.Encoder
	err     error
}

func (w *wire) send(event native.Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.err = w.encoder.Encode(event)
	}
	return w.err
}

func (w *wire) failure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if errors.Is(w.err, io.ErrClosedPipe) {
		return nil
	}
	return w.err
}

func (w *wire) relay(event agent.Event) {
	switch event.Kind {
	case agent.EventRunStarted:
		_ = w.send(native.Event{Type: native.EventRunStarted})
	case agent.EventToolStarted:
		var args map[string]any
		_ = json.Unmarshal([]byte(event.Part.Arguments), &args)
		_ = w.send(native.Event{
			Type: native.EventToolStarted, ToolCallID: event.Part.ID, ToolName: event.Part.Name,
			ToolLabel: event.Part.Label, ToolArgs: args,
		})
	case agent.EventToolEnded:
		_ = w.send(native.Event{Type: native.EventToolEnded, ToolCallID: event.Part.ID, ToolName: event.Part.Name})
	case agent.EventMessage:
		if event.Message.Role == llm.RoleAssistant {
			_ = w.send(native.Event{
				Type: native.EventAssistant, Text: event.Message.Text(),
				StopReason: string(event.Message.StopReason), Error: event.Message.Error,
			})
		}
	case agent.EventSettled:
		_ = w.send(native.Event{Type: native.EventSettled, Aborted: event.Aborted})
	case agent.EventTextDelta, agent.EventThinkingDelta, agent.EventToolCallDelta, agent.EventRestored,
		agent.EventLost, agent.EventApprovalRequested, agent.EventApprovalResolved,
		agent.EventCompacted, agent.EventCompactionUndone:
	}
}
