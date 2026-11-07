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
	case request.Caller.AgentID == "":
		return AttachResult{}, domain.Errorf(domain.CodeUnauthorized, "member attach needs an agent id")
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
		if err := q.SetAgentSession(ctx, storedb.SetAgentSessionParams{ID: k.rootID, SessionFile: request.SessionFile, Now: now}); err != nil {
			return err
		}
		return appendJournal(ctx, q, k.team, k.rootID, "attached", map[string]any{"epoch": epoch}, now)
	})
	if err != nil {
		return AttachResult{}, err
	}
	attached = true
	k.resumeTeam(ctx)
	k.deliver(k.rootID, kindNotice)
	depth, maxDepth := 0, k.maxDepth()
	return AttachResult{
		Caller:       Caller{AgentID: k.rootID, Epoch: epoch},
		Name:         domain.RootName,
		Tools:        protocol.ToolsFor(depth, maxDepth),
		SystemPrompt: protocol.SystemPromptFor(canDelegate(depth, maxDepth)),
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
	// Only attachRoot, which proves the root token, may become the root. A
	// member attach that claims the root id must be rejected before the lease
	// check, because root epochs are small and therefore guessable.
	if request.Caller.AgentID == k.rootID {
		return AttachResult{}, domain.Errorf(domain.CodeUnauthorized,
			"the root agent can only attach with the root token")
	}
	if err := k.checkLease(ctx, request.Caller); err != nil {
		return AttachResult{}, err
	}
	row, err := k.agent(ctx, request.Caller.AgentID)
	if err != nil {
		return AttachResult{}, err
	}
	// A stopped row means its process is gone: the kernel marks a revived
	// child starting before it launches it. Refusing stopped rows keeps a
	// survivor of a previous kernel from acting on an unchanged epoch.
	if domain.Status(row.Status) == domain.StatusStopped {
		return AttachResult{}, domain.Errorf(domain.CodeStaleLease, "agent %s is stopped", request.Caller.AgentID)
	}
	if request.SessionFile != "" && request.SessionFile != row.SessionFile {
		if err := k.claimSession(ctx, request.Caller, request.SessionFile); err != nil {
			return AttachResult{}, err
		}
	}
	err = k.leasedTx(ctx, request.Caller, func(q *storedb.Queries) error {
		return appendJournal(ctx, q, k.team, row.ID, "attached", map[string]any{"epoch": request.Caller.Epoch}, k.nowMS())
	})
	if err != nil {
		return AttachResult{}, err
	}
	depth, maxDepth := int(row.Depth), k.maxDepth()
	return AttachResult{
		Caller:       request.Caller,
		Name:         domain.Address(row.Path),
		Tools:        protocol.ToolsFor(depth, maxDepth),
		SystemPrompt: protocol.SystemPromptFor(canDelegate(depth, maxDepth)),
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

// AuthorizeRoot proves the caller is the attached root. The token is required
// in addition to the lease so a member that somehow learns the root id and
// epoch still cannot shut the kernel down.
func (k *Kernel) AuthorizeRoot(ctx context.Context, caller Caller, rootToken string) error {
	if err := k.authorizeRootToken(rootToken); err != nil {
		return err
	}
	if caller.AgentID != k.rootID {
		return domain.Errorf(domain.CodeUnauthorized, "only the root agent can do this")
	}
	return k.checkLease(ctx, caller)
}

// AuthorizeRootToken reports whether token is the kernel's root token. Callers
// that expose team-wide state use it to tell the trusted root from members.
func (k *Kernel) AuthorizeRootToken(token string) error { return k.authorizeRootToken(token) }

// IsRootAgent reports whether id is this kernel's root agent. The id alone is
// not a capability: root calls must also present the root token, which a member
// never sees.
func (k *Kernel) IsRootAgent(id string) bool { return id != "" && id == k.rootID }

func (k *Kernel) Subscribe(filter func(Event) bool) *bus.Subscription[Event] {
	return k.bus.Subscribe(filter)
}
