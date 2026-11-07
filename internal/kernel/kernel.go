package kernel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fredrir/dot-agents/internal/bus"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/spill"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	busCapacity     = 512
	shutdownTimeout = 10 * time.Second
	rootDescription = "root agent"

	// RootTokenHeader carries the kernel's root attach token on the Attach RPC.
	// It is a request header so the wire protobuf does not expose the secret.
	RootTokenHeader = "X-Dot-Agents-Root-Token"
	rootTokenBytes  = 32
)

// GenerateRootToken returns a fresh token that proves the caller may attach as root.
func GenerateRootToken() (string, error) {
	raw := make([]byte, rootTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("root token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Execution modes for the whole team. They match agent.Mode's wire values.
const (
	// ModeSmart is the default: autonomy inside the workspace, with approval
	// at the boundary and for unknown tools.
	ModeSmart  = "smart"
	ModeNormal = "normal"
	ModePlan   = "plan"
	ModeAuto   = "auto"
)

func normalizeMode(mode string) (string, bool) {
	switch mode {
	case "", ModeSmart:
		return ModeSmart, true
	case ModeNormal, ModePlan, ModeAuto:
		return mode, true
	default:
		return ModeSmart, false
	}
}

type Launcher struct {
	Command string
	Args    []string
}

type Options struct {
	Team string
	// Cwd is the launch directory for a new conversation. When Team already
	// exists, Start uses the project stored with it instead.
	Cwd    string
	Socket string
	Store  *store.Store
	Layout paths.Layout
	// RootToken authenticates the one root Attach. Empty rejects every root
	// attach; processes that start the kernel must generate and share one.
	RootToken string
	// SettingsJSON is the trusted subagents configuration, supplied by the
	// process that starts the kernel. Attach requests can never replace it.
	SettingsJSON []byte
	// BridgeEntry and Launcher configure children before any root attaches.
	BridgeEntry string
	Launcher    Launcher
	NewRuntime  func(Launcher) runtime.Runtime
	Logger      *slog.Logger
	Now         func() time.Time
	// Mode is the team's initial execution mode; empty means smart.
	Mode string
}

type Caller struct {
	AgentID  string
	Epoch    int64
	DialogID int64
}

type Kernel struct {
	team   string
	cwd    string
	socket string
	store  *store.Store
	layout paths.Layout
	log    *slog.Logger
	now    func() time.Time
	bus    *bus.Bus[Event]
	spill  *spill.Spiller
	// noticeSpill keeps the full text of an oversized settlement or crash
	// notice while the parent receives only the capped head.
	noticeSpill *spill.Spiller
	status      *statusWriter
	rootKey     string
	warn        []string

	epoch  int64
	rootID string

	mu           sync.Mutex
	settings     config.Settings
	rt           runtime.Runtime
	bridgeEntry  string
	mode         string
	rootAttached bool
	slots        chan struct{}
	live         map[string]*child
	scheduled    map[string]bool
	signals      map[string]chan struct{}
	responders   map[int64]*responder
	dialogTimer  map[int64]*time.Timer
	rootRunning  bool
	closed       bool

	lifetime context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func New(opts Options) *Kernel {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	mode, valid := normalizeMode(opts.Mode)
	if !valid {
		logger.Warn("invalid team mode, using smart", "mode", opts.Mode)
	}
	settings, warnings := config.Parse(opts.SettingsJSON)
	var rt runtime.Runtime
	if opts.NewRuntime != nil {
		rt = opts.NewRuntime(opts.Launcher)
	}
	lifetime, cancel := context.WithCancel(context.Background())
	k := &Kernel{
		team:        opts.Team,
		cwd:         opts.Cwd,
		socket:      opts.Socket,
		store:       opts.Store,
		layout:      opts.Layout,
		log:         logger,
		now:         now,
		bus:         bus.New[Event](busCapacity),
		spill:       spill.New(opts.Layout.Spill(opts.Team), spill.DefaultMaxBytes, spill.DefaultMaxLines),
		noticeSpill: spill.New(opts.Layout.Spill(opts.Team), noticeCapBytes, noticeCapLines),
		rootKey:     opts.RootToken,
		warn:        warnings,
		settings:    settings,
		rt:          rt,
		bridgeEntry: opts.BridgeEntry,
		mode:        mode,
		slots:       make(chan struct{}, settings.Concurrency),
		live:        map[string]*child{},
		scheduled:   map[string]bool{},
		signals:     map[string]chan struct{}{},
		responders:  map[int64]*responder{},
		dialogTimer: map[int64]*time.Timer{},
		lifetime:    lifetime,
		cancel:      cancel,
	}
	k.status = newStatusWriter(k)
	return k
}

// Start takes the team's kernel lease and marks children of any previous kernel as stopped.
func (k *Kernel) Start(ctx context.Context) error {
	now := k.nowMS()
	err := k.store.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: k.team, Cwd: k.cwd, Now: now}); err != nil {
			return fmt.Errorf("upsert team: %w", err)
		}
		// UpsertTeam preserves the project of an existing conversation. Use
		// that stored project for the resumed session, even when the kernel
		// was launched from another directory.
		team, err := q.GetTeam(ctx, k.team)
		if err != nil {
			return fmt.Errorf("read team: %w", err)
		}
		switch {
		case team.Cwd != "":
			k.cwd = team.Cwd
		case k.cwd != "":
			// Heal conversations created before cwd was always recorded.
			if err := q.SetTeamCwd(ctx, storedb.SetTeamCwdParams{ID: k.team, Cwd: k.cwd, Now: now}); err != nil {
				return fmt.Errorf("set team cwd: %w", err)
			}
		}
		if err := k.backfillTranscriptMetadata(ctx, q); err != nil {
			return err
		}
		epoch, err := q.BumpKernelEpoch(ctx, storedb.BumpKernelEpochParams{ID: k.team, Now: now})
		if err != nil {
			return fmt.Errorf("kernel lease: %w", err)
		}
		k.epoch = epoch
		root, err := k.ensureRoot(ctx, q, now)
		if err != nil {
			return err
		}
		k.rootID = root
		if err := q.StopLiveChildren(ctx, storedb.StopLiveChildrenParams{TeamID: k.team, Now: now}); err != nil {
			return fmt.Errorf("stop stale children: %w", err)
		}
		// Marking children stopped does not invalidate a process that survived
		// the previous kernel. Bumping every child epoch does, so a stale child
		// can neither attach nor act with its old lease.
		agents, err := q.ListAgents(ctx, k.team)
		if err != nil {
			return fmt.Errorf("list agents: %w", err)
		}
		for _, agent := range agents {
			if agent.ID == k.rootID {
				continue
			}
			if _, err := q.BumpAgentEpoch(ctx, storedb.BumpAgentEpochParams{ID: agent.ID, Now: now}); err != nil {
				return fmt.Errorf("agent lease: %w", err)
			}
		}
		if err := q.CancelTeamDialogs(ctx, storedb.CancelTeamDialogsParams{TeamID: k.team, Now: now}); err != nil {
			return fmt.Errorf("cancel stale dialogs: %w", err)
		}
		return q.InterruptTeamWaits(ctx, storedb.InterruptTeamWaitsParams{TeamID: k.team, Now: now})
	})
	if err != nil {
		return err
	}
	k.journal(ctx, "", "kernel_started", map[string]any{"epoch": k.epoch})
	return nil
}

func (k *Kernel) ensureRoot(ctx context.Context, q *storedb.Queries, now int64) (string, error) {
	row, err := q.GetAgentByPath(ctx, storedb.GetAgentByPathParams{TeamID: k.team, Path: ""})
	if err == nil {
		return row.ID, nil
	}
	if !store.NotFound(err) {
		return "", fmt.Errorf("root agent: %w", err)
	}
	id := newID()
	err = q.InsertAgent(ctx, storedb.InsertAgentParams{
		ID: id, TeamID: k.team, Name: "", Path: "", Description: rootDescription, Depth: 0,
		Mode: string(domain.ModeRoot), Status: string(domain.StatusIdle), Cwd: k.cwd, Now: now,
	})
	if err != nil {
		return "", fmt.Errorf("insert root agent: %w", err)
	}
	return id, nil
}

// Mode reports the team's current execution mode.
func (k *Kernel) Mode() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.mode
}

// maxDepth is the deepest delegation level the team settings allow.
func (k *Kernel) maxDepth() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.settings.MaxDepth
}

// canDelegate reports whether an agent at depth may start more children.
func canDelegate(depth, maxDepth int) bool { return depth < maxDepth }

// SetMode changes the team's execution mode. New children start in it and every
// live process that implements runtime.ModeSetter is told before its next tool
// call. An invalid mode is rejected without changing state. Mode is in-memory
// team state: after a kernel restart it starts over as smart.
func (k *Kernel) SetMode(mode string) error {
	normalized, valid := normalizeMode(mode)
	if !valid {
		return fmt.Errorf("unknown execution mode %q", mode)
	}
	k.mu.Lock()
	changed := k.mode != normalized
	k.mode = normalized
	if changed {
		for _, c := range k.live {
			k.applyModeLocked(c, normalized)
		}
	}
	k.mu.Unlock()
	if changed {
		k.journal(context.Background(), "", "mode_changed", map[string]any{"mode": normalized})
	}
	return nil
}

// applyModeLocked asks one process to change mode; non-native runtimes may not
// implement ModeSetter, in which case only future children see the new mode.
func (k *Kernel) applyModeLocked(c *child, mode string) {
	setter, ok := c.proc.(runtime.ModeSetter)
	if !ok {
		return
	}
	if err := setter.SetMode(mode); err != nil {
		k.log.Warn("set agent mode", "agent", c.id, "mode", mode, "err", err)
	}
}

func (k *Kernel) Done() <-chan struct{} { return k.lifetime.Done() }

func (k *Kernel) Shutdown(ctx context.Context) {
	k.mu.Lock()
	if k.closed {
		k.mu.Unlock()
		return
	}
	k.closed = true
	children := make([]*child, 0, len(k.live))
	for _, c := range k.live {
		children = append(children, c)
	}
	timers := k.dialogTimer
	k.dialogTimer = map[int64]*time.Timer{}
	k.mu.Unlock()
	k.cancel()
	k.status.stop()
	for _, timer := range timers {
		timer.Stop()
	}
	if err := k.tx(ctx, func(q *storedb.Queries) error {
		return q.CancelTeamDialogs(ctx, storedb.CancelTeamDialogsParams{TeamID: k.team, Now: k.nowMS()})
	}); err != nil {
		k.log.Warn("cancel dialogs", "err", err)
	}
	k.stopResponders(ctx)

	stopCtx, cancel := context.WithTimeout(ctx, shutdownTimeout)
	defer cancel()
	var stopping sync.WaitGroup
	for _, c := range children {
		stopping.Go(func() { k.stopChild(stopCtx, c, true) })
	}
	stopping.Wait()
	now := k.nowMS()
	if err := k.tx(ctx, func(q *storedb.Queries) error {
		return q.InterruptTeamWaits(ctx, storedb.InterruptTeamWaitsParams{TeamID: k.team, Now: now})
	}); err != nil {
		k.log.Warn("interrupt waits", "err", err)
	}
	// Events from the exited processes have all been consumed by now; persist
	// whatever coalesced status updates are still in memory before closing.
	k.wg.Wait()
	k.status.flush(context.WithoutCancel(ctx))
	k.journal(ctx, "", "kernel_stopped", map[string]any{"epoch": k.epoch})
	k.bus.Close()
}

func (k *Kernel) tx(ctx context.Context, fn func(q *storedb.Queries) error) error {
	return k.store.FencedTx(ctx, k.team, k.epoch, fn)
}

func (k *Kernel) leasedTx(ctx context.Context, caller Caller, fn func(q *storedb.Queries) error) error {
	return k.tx(ctx, func(q *storedb.Queries) error {
		if err := store.CheckLease(ctx, q, caller.AgentID, caller.Epoch); err != nil {
			return err
		}
		return fn(q)
	})
}

func (k *Kernel) checkLease(ctx context.Context, caller Caller) error {
	return store.CheckLease(ctx, k.store.Q(), caller.AgentID, caller.Epoch)
}

func (k *Kernel) nowMS() int64 { return k.now().UnixMilli() }

func (k *Kernel) journal(ctx context.Context, agentID, kind string, data any) {
	if err := k.tx(ctx, func(q *storedb.Queries) error {
		return appendJournal(ctx, q, k.team, agentID, kind, data, k.nowMS())
	}); err != nil {
		k.log.Warn("journal append", "kind", kind, "err", err)
	}
}

// appendJournal encodes and inserts one audit row inside an existing
// transaction, so status/settle/inbox writes do not pay for a second commit.
func appendJournal(ctx context.Context, q *storedb.Queries, team, agentID, kind string, data any, now int64) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode journal %s: %w", kind, err)
	}
	return q.AppendJournal(ctx, storedb.AppendJournalParams{
		TeamID: team, AgentID: agentID, Now: now, Kind: kind, Data: string(encoded),
	})
}

func (k *Kernel) agent(ctx context.Context, id string) (storedb.Agent, error) {
	row, err := k.store.Q().GetAgent(ctx, id)
	if store.NotFound(err) {
		return storedb.Agent{}, domain.Errorf(domain.CodeNotFound, "agent %s not found", id)
	}
	if err != nil {
		return storedb.Agent{}, fmt.Errorf("get agent: %w", err)
	}
	// A kernel only serves its own team; an id from another conversation must
	// not authenticate against this one.
	if row.TeamID != k.team {
		return storedb.Agent{}, domain.Errorf(domain.CodeNotFound, "agent %s not found", id)
	}
	return row, nil
}

func (k *Kernel) agentByAddress(ctx context.Context, address string) (storedb.Agent, error) {
	row, err := k.store.Q().GetAgentByPath(ctx, storedb.GetAgentByPathParams{TeamID: k.team, Path: domain.PathOf(address)})
	if store.NotFound(err) {
		return storedb.Agent{}, domain.Errorf(domain.CodeNotFound, "agent %q not found in this subagent tree", address)
	}
	if err != nil {
		return storedb.Agent{}, fmt.Errorf("get agent: %w", err)
	}
	return row, nil
}

func (k *Kernel) setStatus(ctx context.Context, id string, status domain.Status) {
	k.status.queue(ctx, id, statusUpdate{Status: string(status)})
}

func parentID(row storedb.Agent) string {
	if row.ParentID.Valid {
		return row.ParentID.String
	}
	return ""
}

func nullString(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

func newID() string { return uuid.Must(uuid.NewV7()).String() }
