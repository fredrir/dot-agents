package kernel

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	EnvSocket = "DOT_AGENTS_SOCKET"
	EnvAgent  = "DOT_AGENTS_AGENT_ID"
	EnvEpoch  = "DOT_AGENTS_LEASE_EPOCH"

	// EnvRootToken authenticates the bridge's one root attach. The kernel reads
	// it at startup and clears it before launching children.
	EnvRootToken = "DOT_AGENTS_ROOT_TOKEN"
	// EnvSettingsJSON, EnvBridgeEntry and EnvLauncherJSON carry trusted start
	// configuration from the process that launches the kernel. They are not
	// secrets; the root attach request can never replace them.
	EnvSettingsJSON = "DOT_AGENTS_SETTINGS_JSON"
	EnvBridgeEntry  = "DOT_AGENTS_BRIDGE_ENTRY"
	EnvLauncherJSON = "DOT_AGENTS_LAUNCHER"
)

type child struct {
	id    string
	epoch int64
	proc  runtime.Process
	// taskSeq is the spawn task waiting to be acknowledged, or zero once the child has started.
	taskSeq int64

	mu           sync.Mutex
	status       domain.Status
	lastActive   time.Time
	stopping     bool
	resumeOnStop bool
	idleTimer    *time.Timer
	exited       chan struct{}

	closing         string
	stopReason      string
	errorMessage    string
	toParentLast    bool
	parentAddress   string
	activeTools     map[string]string
	activeToolOrder []string
}

func (c *child) currentStatus() domain.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// schedule starts an agent's process in the background once a concurrency slot frees.
func (k *Kernel) schedule(id string) {
	k.mu.Lock()
	if k.closed || k.rt == nil || k.live[id] != nil || k.scheduled[id] {
		k.mu.Unlock()
		return
	}
	k.scheduled[id] = true
	k.mu.Unlock()
	k.wg.Go(func() {
		defer func() {
			k.mu.Lock()
			delete(k.scheduled, id)
			k.mu.Unlock()
		}()
		if err := k.acquireSlot(k.lifetime); err != nil {
			return
		}
		if err := k.startProcess(k.lifetime, id); err != nil {
			k.releaseSlot()
			k.log.Warn("start agent", "agent", id, "err", err)
		}
	})
}

func (k *Kernel) acquireSlot(ctx context.Context) error {
	for {
		select {
		case k.slots <- struct{}{}:
			return nil
		default:
		}
		if victim := k.idleVictim(); victim != nil {
			go k.stopChild(ctx, victim, false)
		}
		select {
		case k.slots <- struct{}{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (k *Kernel) releaseSlot() {
	select {
	case <-k.slots:
	default:
	}
}

func (k *Kernel) idleVictim() *child {
	k.mu.Lock()
	defer k.mu.Unlock()
	var victim *child
	for _, c := range k.live {
		c.mu.Lock()
		eligible := c.status == domain.StatusIdle && !c.stopping
		older := victim == nil || c.lastActive.Before(victim.lastActive)
		c.mu.Unlock()
		if eligible && older {
			victim = c
		}
	}
	return victim
}

func (k *Kernel) startProcess(ctx context.Context, id string) error {
	row, err := k.agent(ctx, id)
	if err != nil {
		return err
	}
	task, err := k.pendingTask(ctx, id)
	if err != nil {
		return fmt.Errorf("pending inbox: %w", err)
	}
	var epoch int64
	now := k.nowMS()
	err = k.tx(ctx, func(q *storedb.Queries) error {
		var err error
		if epoch, err = q.BumpAgentEpoch(ctx, storedb.BumpAgentEpochParams{ID: id, Now: now}); err != nil {
			return fmt.Errorf("agent lease: %w", err)
		}
		if err := q.SetResumePending(ctx, storedb.SetResumePendingParams{ID: id, ResumePending: 0, Now: now}); err != nil {
			return err
		}
		return q.SetAgentStarted(ctx, storedb.SetAgentStartedParams{ID: id, Status: string(domain.StatusStarting), Now: now})
	})
	if err != nil {
		return err
	}
	spec := k.spec(row, epoch)
	if task != nil {
		parts, err := decodeParts(task.Body)
		if err != nil {
			return err
		}
		spec.Prompt = strings.Join(parts, "\n\n")
	}
	k.mu.Lock()
	rt := k.rt
	k.mu.Unlock()
	proc, err := rt.Start(ctx, spec)
	if err != nil {
		k.failStart(ctx, row, err)
		return nil
	}
	c := &child{
		id: id, epoch: epoch, proc: proc, status: domain.StatusStarting, lastActive: k.now(),
		exited: make(chan struct{}), parentAddress: parentAddressOf(row), activeTools: map[string]string{},
	}
	if task != nil {
		c.taskSeq = task.Seq
	}
	k.mu.Lock()
	k.live[id] = c
	if k.mode != spec.Mode {
		k.applyModeLocked(c, k.mode)
	}
	closed := k.closed
	k.mu.Unlock()
	k.journal(ctx, id, "process_started", map[string]any{"epoch": epoch, "resumed": row.SessionFile != ""})
	k.publishAgent(ctx, id)
	k.wg.Go(func() { k.supervise(ctx, c) })
	if closed {
		k.stopChild(context.WithoutCancel(ctx), c, true)
	}
	return nil
}

func (k *Kernel) spec(row storedb.Agent, epoch int64) runtime.Spec {
	k.mu.Lock()
	settings, bridge, mode := k.settings, k.bridgeEntry, k.mode
	k.mu.Unlock()
	spec := runtime.Spec{
		AgentID:        row.ID,
		Cwd:            row.Cwd,
		SessionDir:     k.layout.Sessions(k.team),
		SessionFile:    row.SessionFile,
		Model:          row.Model,
		Thinking:       row.Thinking,
		Mode:           mode,
		Extensions:     settings.DefaultExtensions,
		HasExtensions:  settings.HasExtensions,
		BridgeEntry:    bridge,
		ForwardDialogs: true,
		Env: []string{
			EnvSocket + "=" + k.socket,
			EnvAgent + "=" + row.ID,
			EnvEpoch + "=" + strconv.FormatInt(epoch, 10),
		},
	}
	if spec.SessionFile == "" {
		spec.SessionID = row.ID
	}
	return spec
}

func (k *Kernel) failStart(ctx context.Context, row storedb.Agent, cause error) {
	now := k.nowMS()
	err := k.tx(ctx, func(q *storedb.Queries) error {
		if err := q.SetAgentStatus(ctx, storedb.SetAgentStatusParams{ID: row.ID, Status: string(domain.StatusStopped), Now: now}); err != nil {
			return err
		}
		return q.SetAgentError(ctx, storedb.SetAgentErrorParams{ID: row.ID, LastError: cause.Error(), Now: now})
	})
	if err != nil {
		k.log.Warn("record start failure", "agent", row.ID, "err", err)
	}
	k.journal(ctx, row.ID, "process_failed", map[string]any{"error": cause.Error()})
	k.publishAgent(ctx, row.ID)
	k.notifyParent(ctx, row, domain.StopError, "", false, cause.Error())
}

func (k *Kernel) supervise(parent context.Context, c *child) {
	ctx := context.WithoutCancel(parent)
	for event := range c.proc.Events() {
		k.onEvent(ctx, c, event)
	}
}

func (k *Kernel) onEvent(ctx context.Context, c *child, event runtime.Event) {
	switch event.Kind {
	case runtime.EventSession:
		k.consumeTask(ctx, c)
		k.recordSession(ctx, c.id, event.SessionFile)
	case runtime.EventRunStarted:
		k.consumeTask(ctx, c)
		c.mu.Lock()
		c.status, c.lastActive = domain.StatusRunning, k.now()
		if c.idleTimer != nil {
			c.idleTimer.Stop()
		}
		c.mu.Unlock()
		k.setStatus(ctx, c.id, domain.StatusRunning)
	case runtime.EventToolStarted:
		c.mu.Lock()
		c.activeTools[event.ToolCallID] = event.ToolLabel
		c.activeToolOrder = append(c.activeToolOrder, event.ToolCallID)
		c.toParentLast = event.ToolName == protocol.ToolSendMessage && argString(event.ToolArgs, "agent") == c.parentAddress
		c.mu.Unlock()
		k.setTool(ctx, c.id, event.ToolLabel, 1)
	case runtime.EventToolEnded:
		k.setTool(ctx, c.id, c.endTool(event.ToolCallID), 0)
	case runtime.EventAssistant:
		c.mu.Lock()
		if event.Text != "" {
			c.closing = event.Text
		}
		c.stopReason, c.errorMessage = event.StopReason, event.ErrorMessage
		c.mu.Unlock()
	case runtime.EventPromptRejected:
		c.mu.Lock()
		c.stopReason, c.errorMessage = "error", event.ErrorMessage
		c.mu.Unlock()
		k.settle(ctx, c, false)
	case runtime.EventDialog:
		k.onDialog(ctx, c, event.Dialog)
	case runtime.EventSettled:
		k.settle(ctx, c, event.Aborted)
	case runtime.EventExited:
		k.onExit(ctx, c, event)
	}
}

func (c *child) endTool(callID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.activeTools, callID)
	order := c.activeToolOrder[:0]
	for _, id := range c.activeToolOrder {
		if _, ok := c.activeTools[id]; ok {
			order = append(order, id)
		}
	}
	c.activeToolOrder = order
	if len(order) == 0 {
		return ""
	}
	return c.activeTools[order[len(order)-1]]
}

// consumeTask acknowledges the spawn task once the child has proven it started a
// session or a turn. Until then the task stays pending, so a restart can hand it
// to the replacement process instead of losing the prompt.
func (k *Kernel) consumeTask(ctx context.Context, c *child) {
	c.mu.Lock()
	seq := c.taskSeq
	c.mu.Unlock()
	if seq == 0 || !k.markDelivered(ctx, c.id, seq) {
		return
	}
	c.mu.Lock()
	if c.taskSeq == seq {
		c.taskSeq = 0
	}
	c.mu.Unlock()
}

func (k *Kernel) recordSession(ctx context.Context, id, file string) {
	err := k.tx(ctx, func(q *storedb.Queries) error {
		return q.SetAgentSession(ctx, storedb.SetAgentSessionParams{ID: id, SessionFile: file, Now: k.nowMS()})
	})
	if err != nil {
		k.log.Warn("record session", "agent", id, "err", err)
	}
}

func (k *Kernel) setTool(ctx context.Context, id, label string, increment int64) {
	err := k.tx(ctx, func(q *storedb.Queries) error {
		return q.SetAgentTool(ctx, storedb.SetAgentToolParams{ID: id, CurrentTool: label, Increment: increment, Now: k.nowMS()})
	})
	if err != nil {
		k.log.Warn("record tool", "agent", id, "err", err)
	}
	k.publishAgent(ctx, id)
}

func (k *Kernel) settle(ctx context.Context, c *child, aborted bool) {
	c.mu.Lock()
	reason := domain.StopReasonFromPi(c.stopReason)
	if aborted {
		reason = domain.StopAborted
	}
	closing, omit, diagnostic := c.closing, c.toParentLast, ""
	if reason == domain.StopError {
		diagnostic = c.errorMessage
	}
	c.closing, c.stopReason, c.errorMessage, c.toParentLast = "", "", "", false
	c.status, c.lastActive = domain.StatusIdle, k.now()
	c.activeTools, c.activeToolOrder = map[string]string{}, nil
	c.mu.Unlock()

	now := k.nowMS()
	err := k.tx(ctx, func(q *storedb.Queries) error {
		if err := q.SetAgentTurnEnded(ctx, storedb.SetAgentTurnEndedParams{
			ID: c.id, StopReason: string(reason), LastError: diagnostic, Now: now,
		}); err != nil {
			return err
		}
		return q.SetAgentStatus(ctx, storedb.SetAgentStatusParams{ID: c.id, Status: string(domain.StatusIdle), Now: now})
	})
	if err != nil {
		k.log.Warn("record settle", "agent", c.id, "err", err)
	}
	k.cancelDialogs(ctx, c.id, false)
	k.journal(ctx, c.id, "settled", map[string]any{"reason": reason})
	k.publishAgent(ctx, c.id)
	if row, err := k.agent(ctx, c.id); err == nil {
		k.notifyParent(ctx, row, reason, closing, omit, diagnostic)
	}
	k.armIdleTimer(c)
}

func (k *Kernel) armIdleTimer(c *child) {
	k.mu.Lock()
	idle := time.Duration(k.settings.IdleTimeoutMin) * time.Minute
	k.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idleTimer != nil {
		c.idleTimer.Stop()
	}
	c.idleTimer = time.AfterFunc(idle, func() {
		if c.currentStatus() == domain.StatusIdle {
			k.stopChild(k.lifetime, c, false)
		}
	})
}

func (k *Kernel) notifyParent(ctx context.Context, row storedb.Agent, reason domain.StopReason, closing string, omit bool, diagnostic string) {
	parent := parentID(row)
	if parent == "" {
		return
	}
	if closing != "" {
		capped, err := k.spill.Cap(row.ID, closing)
		if err != nil {
			k.log.Warn("spill closing message", "agent", row.ID, "err", err)
		} else {
			closing = capped.Text
		}
	}
	parts := protocol.Settlement(domain.Address(row.Path), reason, closing, omit, diagnostic)
	if err := k.enqueue(ctx, parent, row.ID, kindNotice, parts); err != nil {
		k.log.Warn("settlement notice", "agent", row.ID, "err", err)
	}
}

// stopChild ends a live process; resume marks working agents for revival when the team resumes.
func (k *Kernel) stopChild(ctx context.Context, c *child, resume bool) {
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		<-c.exited
		return
	}
	c.stopping = true
	c.resumeOnStop = resume && c.status.Working()
	if c.idleTimer != nil {
		c.idleTimer.Stop()
	}
	c.mu.Unlock()
	if err := c.proc.Stop(ctx); err != nil {
		k.log.Warn("stop agent", "agent", c.id, "err", err)
	}
	<-c.exited
}

func (k *Kernel) onExit(ctx context.Context, c *child, event runtime.Event) {
	k.mu.Lock()
	if k.live[c.id] == c {
		delete(k.live, c.id)
	}
	k.mu.Unlock()
	k.releaseSlot()

	c.mu.Lock()
	intentional, resume, working := c.stopping, c.resumeOnStop, c.status.Working()
	c.status = domain.StatusStopped
	if c.idleTimer != nil {
		c.idleTimer.Stop()
	}
	c.mu.Unlock()

	crashed := !intentional && working
	detail := exitDetail(event)
	now := k.nowMS()
	err := k.tx(ctx, func(q *storedb.Queries) error {
		if err := q.SetAgentStatus(ctx, storedb.SetAgentStatusParams{ID: c.id, Status: string(domain.StatusStopped), Now: now}); err != nil {
			return err
		}
		if resume {
			if err := q.SetResumePending(ctx, storedb.SetResumePendingParams{ID: c.id, ResumePending: 1, Now: now}); err != nil {
				return err
			}
		}
		if crashed {
			return q.SetAgentError(ctx, storedb.SetAgentErrorParams{ID: c.id, LastError: detail, Now: now})
		}
		return nil
	})
	if err != nil && domain.CodeOf(err) != domain.CodeFenced {
		k.log.Warn("record exit", "agent", c.id, "err", err)
	}
	k.cancelDialogs(ctx, c.id, false)
	k.journal(ctx, c.id, "process_exited", map[string]any{"intentional": intentional, "crashed": crashed, "detail": detail})
	k.publishAgent(ctx, c.id)
	close(c.exited)
	if crashed {
		if row, err := k.agent(ctx, c.id); err == nil {
			k.notifyParent(ctx, row, domain.StopError, "", false, detail)
		}
	}
}

func exitDetail(event runtime.Event) string {
	parts := []string{}
	if event.Err != nil && !errors.Is(event.Err, context.Canceled) {
		parts = append(parts, event.Err.Error())
	}
	if event.Stderr != "" {
		parts = append(parts, event.Stderr)
	}
	if len(parts) == 0 {
		return "process exited"
	}
	return strings.Join(parts, "\n\n")
}

// resumeTeam revives agents that were working when their processes stopped.
func (k *Kernel) resumeTeam(ctx context.Context) {
	rows, err := k.store.Q().ListResumePending(ctx, k.team)
	if err != nil {
		k.log.Warn("list resume pending", "err", err)
		return
	}
	for _, row := range rows {
		if row.SessionFile != "" {
			waitInterrupted := false
			if wait, err := k.store.Q().LatestInterruptedWait(ctx, row.ID); err == nil {
				waitInterrupted = wait.CreatedAt >= row.StartedAt
			}
			if err := k.enqueue(ctx, row.ID, "", kindSystem, protocol.Restarted(waitInterrupted)); err != nil {
				k.log.Warn("restart notice", "agent", row.ID, "err", err)
			}
			continue
		}
		k.schedule(row.ID)
	}
}

// pendingTask returns the spawn task that has not been consumed yet, if any.
func (k *Kernel) pendingTask(ctx context.Context, id string) (*storedb.Inbox, error) {
	pending, err := k.store.Q().ListPendingInbox(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range pending {
		if pending[i].Kind == kindTask {
			return &pending[i], nil
		}
	}
	return nil, nil
}

func argString(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return strings.TrimSpace(value)
}
