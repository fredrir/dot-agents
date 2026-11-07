package kernel

import (
	"context"
	"crypto/subtle"
	"fmt"

	"github.com/fredrir/dot-agents/internal/bus"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type AttachRequest struct {
	Caller      Caller
	SessionFile string
	SessionID   string
	Cwd         string
	Model       string
	Thinking    string
	// Root marks a root attach. Root configuration and credentials come from
	// Kernel.Options, never from this request.
	Root bool
	// RootToken must match Options.RootToken for a root attach. Member and
	// responder attaches use their lease instead.
	RootToken string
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
	case request.Root:
		return k.attachRoot(ctx, request)
	case request.Caller.DialogID != 0:
		return k.attachResponder(ctx, request)
	default:
		return k.attachMember(ctx, request)
	}
}

func (k *Kernel) attachRoot(ctx context.Context, request AttachRequest) (AttachResult, error) {
	if err := k.authorizeRootToken(request.RootToken); err != nil {
		return AttachResult{}, err
	}
	k.mu.Lock()
	if k.rootAttached {
		k.mu.Unlock()
		return AttachResult{}, domain.Errorf(domain.CodeUnauthorized,
			"a root is already attached; restart the kernel before attaching another")
	}
	// Reserve the single root slot without holding the lock across database
	// work. A failed attach releases it so the process can retry.
	k.rootAttached = true
	warnings := append([]string(nil), k.warn...)
	k.mu.Unlock()
	attached := false
	defer func() {
		if attached {
			return
		}
		k.mu.Lock()
		k.rootAttached = false
		k.mu.Unlock()
	}()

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
	attached = true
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

// authorizeRootToken compares in constant time so repeated guesses reveal nothing.
func (k *Kernel) authorizeRootToken(token string) error {
	expected := k.rootKey
	if expected == "" || token == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(token)) != 1 {
		return domain.Errorf(domain.CodeUnauthorized, "root attach requires a valid root token")
	}
	return nil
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
		if err := k.claimSession(ctx, request.Caller, request.SessionFile); err != nil {
			return AttachResult{}, err
		}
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

// claimSession lets a member record the new session file its process created.
// It may not swap an existing file or claim the team/root session, another
// agent's file, or a session that already has transcript rows.
func (k *Kernel) claimSession(ctx context.Context, caller Caller, session string) error {
	return k.leasedTx(ctx, caller, func(q *storedb.Queries) error {
		row, err := q.GetAgent(ctx, caller.AgentID)
		if err != nil {
			return fmt.Errorf("get agent: %w", err)
		}
		switch {
		case row.SessionFile == session:
			return nil
		case row.SessionFile != "":
			return domain.Errorf(domain.CodeUnauthorized, "your session is already recorded")
		}
		if err := k.authorizeTranscript(ctx, q, caller, session, true); err != nil {
			return err
		}
		return q.SetAgentSession(ctx, storedb.SetAgentSessionParams{ID: row.ID, SessionFile: session, Now: k.nowMS()})
	})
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
