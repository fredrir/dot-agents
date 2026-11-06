package kernel

import (
	"context"
	"database/sql"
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
)

type Launcher struct {
	Command string
	Args    []string
}

type Options struct {
	Team       string
	Cwd        string
	Socket     string
	Store      *store.Store
	Layout     paths.Layout
	NewRuntime func(Launcher) runtime.Runtime
	Logger     *slog.Logger
	Now        func() time.Time
}

type Caller struct {
	AgentID  string
	Epoch    int64
	DialogID int64
}

type Kernel struct {
	team       string
	cwd        string
	socket     string
	store      *store.Store
	layout     paths.Layout
	newRuntime func(Launcher) runtime.Runtime
	log        *slog.Logger
	now        func() time.Time
	bus        *bus.Bus[Event]
	spill      *spill.Spiller

	epoch  int64
	rootID string

	mu          sync.Mutex
	settings    config.Settings
	rt          runtime.Runtime
	bridgeEntry string
	slots       chan struct{}
	live        map[string]*child
	scheduled   map[string]bool
	signals     map[string]chan struct{}
	responders  map[int64]*responder
	dialogTimer map[int64]*time.Timer
	rootRunning bool
	closed      bool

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
	lifetime, cancel := context.WithCancel(context.Background())
	return &Kernel{
		team:        opts.Team,
		cwd:         opts.Cwd,
		socket:      opts.Socket,
		store:       opts.Store,
		layout:      opts.Layout,
		newRuntime:  opts.NewRuntime,
		log:         logger,
		now:         now,
		bus:         bus.New[Event](busCapacity),
		spill:       spill.New(opts.Layout.Spill(opts.Team), spill.DefaultMaxBytes, spill.DefaultMaxLines),
		settings:    config.Defaults(),
		live:        map[string]*child{},
		scheduled:   map[string]bool{},
		signals:     map[string]chan struct{}{},
		responders:  map[int64]*responder{},
		dialogTimer: map[int64]*time.Timer{},
		lifetime:    lifetime,
		cancel:      cancel,
	}
}

// Start takes the team's kernel lease and marks children of any previous kernel as stopped.
func (k *Kernel) Start(ctx context.Context) error {
	now := k.nowMS()
	err := k.store.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: k.team, Cwd: k.cwd, Now: now}); err != nil {
			return fmt.Errorf("upsert team: %w", err)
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
	k.journal(ctx, "", "kernel_stopped", map[string]any{"epoch": k.epoch})
	k.wg.Wait()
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
	encoded, err := json.Marshal(data)
	if err != nil {
		k.log.Warn("journal encode", "kind", kind, "err", err)
		return
	}
	err = k.tx(ctx, func(q *storedb.Queries) error {
		return q.AppendJournal(ctx, storedb.AppendJournalParams{
			TeamID: k.team, AgentID: agentID, Now: k.nowMS(), Kind: kind, Data: string(encoded),
		})
	})
	if err != nil {
		k.log.Warn("journal append", "kind", kind, "err", err)
	}
}

func (k *Kernel) agent(ctx context.Context, id string) (storedb.Agent, error) {
	row, err := k.store.Q().GetAgent(ctx, id)
	if store.NotFound(err) {
		return storedb.Agent{}, domain.Errorf(domain.CodeNotFound, "agent %s not found", id)
	}
	if err != nil {
		return storedb.Agent{}, fmt.Errorf("get agent: %w", err)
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
	err := k.tx(ctx, func(q *storedb.Queries) error {
		return q.SetAgentStatus(ctx, storedb.SetAgentStatusParams{ID: id, Status: string(status), Now: k.nowMS()})
	})
	if err != nil {
		k.log.Warn("set status", "agent", id, "status", status, "err", err)
	}
	k.publishAgent(ctx, id)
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
