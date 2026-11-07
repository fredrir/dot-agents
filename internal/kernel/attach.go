package kernel

import (
	"context"
	"fmt"

	"github.com/fredrir/dot-agents/internal/bus"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type RootAttach struct {
	SettingsJSON []byte
	BridgeEntry  string
	Launcher     Launcher
}

type AttachRequest struct {
	Caller      Caller
	SessionFile string
	SessionID   string
	Cwd         string
	Model       string
	Thinking    string
	Root        *RootAttach
}

type AttachResult struct {
	Caller       Caller
	Name         string
	Tools        []protocol.Tool
	SystemPrompt string
	Identity     string
	Warnings     []string
	SessionDir   string
}

func (k *Kernel) Attach(ctx context.Context, request AttachRequest) (AttachResult, error) {
	switch {
	case request.Root != nil:
		return k.attachRoot(ctx, request)
	case request.Caller.DialogID != 0:
		return k.attachResponder(ctx, request)
	default:
		return k.attachMember(ctx, request)
	}
}

func (k *Kernel) attachRoot(ctx context.Context, request AttachRequest) (AttachResult, error) {
	settings, warnings := config.Parse(request.Root.SettingsJSON)
	k.mu.Lock()
	k.settings = settings
	k.bridgeEntry = request.Root.BridgeEntry
	k.rt = k.newRuntime(request.Root.Launcher)
	if k.slots == nil {
		k.slots = make(chan struct{}, settings.Concurrency)
	}
	k.mu.Unlock()

	var epoch int64
	now := k.nowMS()
	// The team's cwd is the conversation's project. Start resolves it from the
	// store for existing teams, so attaching the root from another launch
	// directory must not relabel the session or its future children.
	if k.cwd != "" {
		request.Cwd = k.cwd
	}
	err := k.tx(ctx, func(q *storedb.Queries) error {
		var err error
		if epoch, err = q.BumpAgentEpoch(ctx, storedb.BumpAgentEpochParams{ID: k.rootID, Now: now}); err != nil {
			return fmt.Errorf("root lease: %w", err)
		}
		if err := q.SetAgentRoute(ctx, storedb.SetAgentRouteParams{
			ID: k.rootID, Model: request.Model, Thinking: request.Thinking, Cwd: request.Cwd, Now: now,
		}); err != nil {
			return err
		}
		return q.SetAgentSession(ctx, storedb.SetAgentSessionParams{ID: k.rootID, SessionFile: request.SessionFile, Now: now})
	})
	if err != nil {
		return AttachResult{}, err
	}
	k.journal(ctx, k.rootID, "attached", map[string]any{"epoch": epoch})
	k.resumeTeam(ctx)
	k.deliver(k.rootID, kindNotice)
	return AttachResult{
		Caller:       Caller{AgentID: k.rootID, Epoch: epoch},
		Name:         domain.RootName,
		Tools:        protocol.Tools(),
		SystemPrompt: protocol.SystemPrompt(),
		Identity:     protocol.RootIdentity(),
		Warnings:     warnings,
		SessionDir:   k.layout.Sessions(k.team),
	}, nil
}

func (k *Kernel) attachMember(ctx context.Context, request AttachRequest) (AttachResult, error) {
	if err := k.checkLease(ctx, request.Caller); err != nil {
		return AttachResult{}, err
	}
	row, err := k.agent(ctx, request.Caller.AgentID)
	if err != nil {
		return AttachResult{}, err
	}
	if request.SessionFile != "" && request.SessionFile != row.SessionFile {
		k.recordSession(ctx, row.ID, request.SessionFile)
	}
	k.journal(ctx, row.ID, "attached", map[string]any{"epoch": request.Caller.Epoch})
	return AttachResult{
		Caller:       request.Caller,
		Name:         domain.Address(row.Path),
		Tools:        protocol.Tools(),
		SystemPrompt: protocol.SystemPrompt(),
		Identity:     k.identityOf(row),
		SessionDir:   k.layout.Sessions(k.team),
	}, nil
}

func (k *Kernel) ReportActivity(ctx context.Context, caller Caller, running bool) error {
	if err := k.checkLease(ctx, caller); err != nil {
		return err
	}
	if caller.AgentID != k.rootID {
		return nil
	}
	k.mu.Lock()
	k.rootRunning = running
	k.mu.Unlock()
	k.publishAgent(ctx, k.rootID)
	return nil
}

func (k *Kernel) AuthorizeRoot(ctx context.Context, caller Caller) error {
	if caller.AgentID != k.rootID {
		return domain.Errorf(domain.CodeUnauthorized, "only the root agent can do this")
	}
	return k.checkLease(ctx, caller)
}

func (k *Kernel) Subscribe(filter func(Event) bool) *bus.Subscription[Event] {
	return k.bus.Subscribe(filter)
}
