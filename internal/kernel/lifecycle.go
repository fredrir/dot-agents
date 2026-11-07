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

	// noticeCapBytes bounds one settlement or crash notice delivered to a
	// parent. The full text is kept in the spill file named by the marker, so
	// capping the notice does not lose evidence.
	noticeCapBytes = 4 << 10
	// noticeCapLines is generous because bytes bind first; it only stops a
	// pathological run of tiny lines from beating the byte cap.
	noticeCapLines = 1000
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
	detail, truncated := k.capNotice(row.ID+"-diagnostic", cause.Error())
	err := k.tx(ctx, func(q *storedb.Queries) error {
		if err := q.SetAgentStatus(ctx, storedb.SetAgentStatusParams{ID: row.ID, Status: string(domain.StatusStopped), Now: now}); err != nil {
			return err
		}
		if err := q.SetAgentError(ctx, storedb.SetAgentErrorParams{ID: row.ID, LastError: detail, Now: now}); err != nil {
			return err
		}
		return appendJournal(ctx, q, k.team, row.ID, "process_failed", map[string]any{"error": detail, "truncated": truncated}, now)
	})
	if err != nil {
		k.log.Warn("record start failure", "agent", row.ID, "err", err)
	}
	k.publishAgent(ctx, row.ID)
	k.notifyParent(ctx, row, domain.StopError, "", false, detail)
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
		epoch := c.epoch
		c.mu.Unlock()
		k.setStatus(ctx, c.id, domain.StatusRunning)
		// One audit row per turn makes it possible to separate turn starts from
		// settle/exit rows when reading a transcript of journal events.
		k.journal(ctx, c.id, "run_started", map[string]any{"epoch": epoch})
	case runtime.EventToolStarted:
		c.mu.Lock()
		c.activeTools[event.ToolCallID] = event.ToolLabel
		c.activeToolOrder = append(c.activeToolOrder, event.ToolCallID)
		c.toParentLast = event.ToolName == protocol.ToolSendMessage && argString(event.ToolArgs, "agent") == c.parentAddress
		status := c.status
		c.mu.Unlock()
		// Tool status is presentation state: coalesce bursts into one write and
		// one publish per flush interval while keeping tool_calls exact.
		k.status.queue(ctx, c.id, statusUpdate{Status: string(status), Tool: event.ToolLabel, HasTool: true, Increment: 1})
	case runtime.EventToolEnded:
		label, status := c.endTool(event.ToolCallID)
		k.status.queue(ctx, c.id, statusUpdate{Status: string(status), Tool: label, HasTool: true})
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

func (c *child) endTool(callID string) (string, domain.Status) {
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
		return "", c.status
	}
	return c.activeTools[order[len(order)-1]], c.status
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

	closing, closingTruncated := k.capNotice(c.id+"-closing", closing)
	diagnostic, diagnosticTruncated := k.capNotice(c.id+"-diagnostic", diagnostic)
	// When the child's last action was a message to its parent, the parent has
	// already seen the result. A completed settlement would only repeat it, so
	// it is suppressed; failures and aborts still notify because the message
	// does not explain them.
	notify := !omit || reason != domain.StopCompleted

	// Fold any coalesced tool delta into the turn-end transaction. Applying the
	// pending update first keeps tool_calls exact, and SetAgentTurnEnded clears
	// current_tool, so a late flush can never resurrect the running label.
	pending, hasPending := k.status.takeForSettle(c.id)
	now := k.nowMS()
	err := k.tx(ctx, func(q *storedb.Queries) error {
		if hasPending {
			if err := applyStatus(ctx, q, c.id, pending, now); err != nil {
				return err
			}
		}
		if err := q.SetAgentTurnEnded(ctx, storedb.SetAgentTurnEndedParams{
			ID: c.id, StopReason: string(reason), LastError: diagnostic, Now: now,
		}); err != nil {
			return err
		}
		if err := q.SetAgentStatus(ctx, storedb.SetAgentStatusParams{ID: c.id, Status: string(domain.StatusIdle), Now: now}); err != nil {
			return err
		}
		return appendJournal(ctx, q, k.team, c.id, "settled", map[string]any{
			"reason": reason, "closingBytes": len(closing), "closingTruncated": closingTruncated,
			"diagnosticTruncated": diagnosticTruncated, "noticeParts": len(protocol.Settlement("", reason, closing, omit, diagnostic)),
			"notified": notify,
		}, now)
	})
	if err != nil {
		k.log.Warn("record settle", "agent", c.id, "err", err)
	}
	k.cancelDialogs(ctx, c.id, false)
	if row, err := k.agent(ctx, c.id); err == nil {
		k.publishRow(row)
		if notify {
			k.notifyParent(ctx, row, reason, closing, omit, diagnostic)
		}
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
	parts := protocol.Settlement(domain.Address(row.Path), reason, closing, omit, diagnostic)
	if err := k.enqueue(ctx, parent, row.ID, kindNotice, parts); err != nil {
		k.log.Warn("settlement notice", "agent", row.ID, "err", err)
	}
}

// capNotice bounds text that the kernel delivers to a parent or stores as a
// last error. The full text is spilled, so the notice names the file that
// still has all of it. Callers pass the capped text on so one oversized
// closing message does not cost a token flood or a second spill.
func (k *Kernel) capNotice(label, text string) (string, bool) {
	if len(text) <= noticeCapBytes {
		return text, false
	}
	capped, err := k.noticeSpill.Cap(label, text)
	if err != nil {
		k.log.Warn("spill notice", "agent", label, "err", err)
		return truncateNotice(text), true
	}
	return capped.Text, capped.Truncated
}

// truncateNotice is the no-spill fallback: it keeps a 4 KiB head on a newline
// boundary and says how much was dropped.
func truncateNotice(text string) string {
	head := strings.ToValidUTF8(text[:noticeCapBytes], "")
	if end := strings.LastIndexByte(head, '\n'); end > 0 {
		head = head[:end]
	}
	return fmt.Sprintf("%s\n\n[truncated: %d of %d bytes; the rest was dropped]", head, len(head), len(text))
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
	detail, detailTruncated := k.capNotice(c.id+"-diagnostic", exitDetail(event))
	now := k.nowMS()
	// Fold the last coalesced tool label and tool_calls delta into the exit
	// transaction, then overwrite both with the stopped state.
	pending, hasPending := k.status.takeForSettle(c.id)
	pending.HasTool = false // stopping clears the label below
	var row storedb.Agent
	err := k.tx(ctx, func(q *storedb.Queries) error {
		if hasPending {
			if err := applyStatus(ctx, q, c.id, pending, now); err != nil {
				return err
			}
		}
		if err := q.SetAgentStopped(ctx, storedb.SetAgentStoppedParams{ID: c.id, Status: string(domain.StatusStopped), Now: now}); err != nil {
			return err
		}
		if resume {
			if err := q.SetResumePending(ctx, storedb.SetResumePendingParams{ID: c.id, ResumePending: 1, Now: now}); err != nil {
				return err
			}
		}
		if crashed {
			if err := q.SetAgentError(ctx, storedb.SetAgentErrorParams{ID: c.id, LastError: detail, Now: now}); err != nil {
				return err
			}
		}
		if err := appendJournal(ctx, q, k.team, c.id, "process_exited", map[string]any{
			"intentional": intentional, "crashed": crashed, "detail": detail, "truncated": detailTruncated,
		}, now); err != nil {
			return err
		}
		var readErr error
		row, readErr = q.GetAgent(ctx, c.id)
		return readErr
	})
	if err != nil && domain.CodeOf(err) != domain.CodeFenced {
		k.log.Warn("record exit", "agent", c.id, "err", err)
	}
	k.cancelDialogs(ctx, c.id, false)
	if row.ID != "" {
		k.publishRow(row)
	}
	close(c.exited)
	if crashed && row.ID != "" {
		k.notifyParent(ctx, row, domain.StopError, "", false, detail)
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
	// One query resolves every agent's last interrupted wait instead of one per
	// resumed agent.
	interrupted, err := k.store.Q().ListInterruptedWaits(ctx, k.team)
	if err != nil {
		k.log.Warn("list interrupted waits", "err", err)
	}
	lastInterrupted := make(map[string]int64, len(interrupted))
	for _, wait := range interrupted {
		lastInterrupted[wait.AgentID] = wait.Latest
	}
	for _, row := range rows {
		if row.SessionFile != "" {
			at, ok := lastInterrupted[row.ID]
			waitInterrupted := ok && at >= row.StartedAt
			// An interrupted wait means no turn was in flight, so the child has
			// nothing to finish. A notice records the restart without starting a
			// turn; the next message revives the child and it sees the notice then.
			kind := kindSystem
			if waitInterrupted {
				kind = kindNotice
			}
			if err := k.enqueue(ctx, row.ID, "", kind, protocol.Restarted(waitInterrupted)); err != nil {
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
