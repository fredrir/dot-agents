package kernel

import (
	"context"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

// statusFlushInterval bounds how long an agent's coalesced status update waits
// in memory. Tool starts and ends arrive in bursts of many per second; the TUI
// only needs the latest label and tool_calls stays exact because the kernel
// accumulates the delta and applies it even when the process exits.
const statusFlushInterval = 150 * time.Millisecond

// statusRetryDelay is the first retry delay after a failed flush. It backs off
// up to statusRetryMax so a broken database does not turn into a hot loop.
const (
	statusRetryDelay = 250 * time.Millisecond
	statusRetryMax   = 5 * time.Second
)

// statusUpdate is one agent's coalesced pending write. Status is always the
// agent's current in-memory status; HasTool reports whether Tool is a change.
type statusUpdate struct {
	Status    string
	Tool      string
	HasTool   bool
	Increment int64
}

func (u *statusUpdate) merge(next statusUpdate) {
	if next.Status != "" {
		u.Status = next.Status
	}
	if next.HasTool {
		u.Tool, u.HasTool = next.Tool, true
	}
	u.Increment += next.Increment
}

// statusWriter owns all tool/status writes. One timer coalesces every child's
// updates into a single SQLite transaction per flush interval, and publishes at
// most one agent event per dirty agent per flush. Idle teams have no timer.
type statusWriter struct {
	kernel *Kernel

	mu    sync.Mutex
	dirty map[string]statusUpdate
	timer *time.Timer
	// generation invalidates a debounce callback that was already running when
	// its timer was stopped by take or flush.
	generation uint64
	stopped    bool
	retry      time.Duration

	// flushMu serializes database flushes so a settle/exit can drain its agent
	// without interleaving with the background writer.
	flushMu sync.Mutex
}

func newStatusWriter(k *Kernel) *statusWriter {
	return &statusWriter{kernel: k, dirty: map[string]statusUpdate{}}
}

// queue records the latest status for an agent and schedules a flush.
func (w *statusWriter) queue(ctx context.Context, id string, update statusUpdate) {
	if update.Status == "" {
		return
	}
	w.mu.Lock()
	current := w.dirty[id]
	current.merge(update)
	w.dirty[id] = current
	if !w.stopped && w.timer == nil {
		w.scheduleLocked(ctx, statusFlushInterval)
	}
	w.mu.Unlock()
}

// takeForSettle removes one agent's pending update after any in-flight flush
// has finished writing and publishing. Without this barrier a flush that
// started before settle could publish its stale running snapshot after the
// settled state, leaving the UI stuck on "running".
func (w *statusWriter) takeForSettle(id string) (statusUpdate, bool) {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()
	return w.take(id)
}

// take removes and returns one agent's pending update, so settle and exit can
// fold its tool delta into their own transaction.
func (w *statusWriter) take(id string) (statusUpdate, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	update, ok := w.dirty[id]
	if ok {
		delete(w.dirty, id)
		if len(w.dirty) == 0 && w.timer != nil {
			w.timer.Stop()
			w.timer = nil
			w.generation++
		}
	}
	return update, ok
}

// scheduleLocked starts a debounce timer. The caller holds w.mu.
func (w *statusWriter) scheduleLocked(ctx context.Context, delay time.Duration) {
	w.generation++
	generation := w.generation
	w.timer = time.AfterFunc(delay, func() { w.flushTimer(ctx, generation) })
}

// flushTimer runs from the debounce timer. A callback superseded by take or
// flush returns without touching the newer timer. The flush context survives
// shutdown cancellation so a final write is not aborted.
func (w *statusWriter) flushTimer(ctx context.Context, generation uint64) {
	w.mu.Lock()
	if generation != w.generation || w.timer == nil {
		w.mu.Unlock()
		return
	}
	w.timer = nil
	w.mu.Unlock()
	w.flush(context.WithoutCancel(ctx))
}

// flush drains every pending update into one transaction, then publishes one
// agent event per dirty agent.
func (w *statusWriter) flush(ctx context.Context) {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()

	w.mu.Lock()
	if len(w.dirty) == 0 {
		w.mu.Unlock()
		return
	}
	dirty := w.dirty
	w.dirty = map[string]statusUpdate{}
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
		w.generation++
	}
	retry := w.retry
	w.mu.Unlock()

	now := w.kernel.nowMS()
	ids := make([]string, 0, len(dirty))
	for id := range dirty {
		ids = append(ids, id)
	}
	err := w.kernel.tx(ctx, func(q *storedb.Queries) error {
		for id, update := range dirty {
			if err := applyStatus(ctx, q, id, update, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if domain.CodeOf(err) == domain.CodeFenced {
			// Another kernel owns the team; its writers own the rows now.
			w.kernel.log.Warn("flush agent status dropped for fenced kernel", "err", err)
			return
		}
		w.kernel.log.Warn("flush agent status", "err", err)
		w.requeue(ctx, dirty, retry)
		return
	}

	w.mu.Lock()
	w.retry = 0
	w.mu.Unlock()
	w.publish(ctx, ids)
}

// requeue puts failed updates back and schedules a backed-off retry.
func (w *statusWriter) requeue(ctx context.Context, dirty map[string]statusUpdate, retry time.Duration) {
	next := retry * 2
	if next == 0 {
		next = statusRetryDelay
	}
	if next > statusRetryMax {
		next = statusRetryMax
	}
	w.mu.Lock()
	for id, update := range dirty {
		current := w.dirty[id]
		current.merge(update)
		w.dirty[id] = current
	}
	w.retry = next
	if !w.stopped && w.timer == nil {
		w.scheduleLocked(ctx, next)
	}
	w.mu.Unlock()
}

// stop disables the debounce timer. Shutdown calls flush after all processes
// have exited so the final state is still persisted.
func (w *statusWriter) stop() {
	w.mu.Lock()
	w.stopped = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
		w.generation++
	}
	w.mu.Unlock()
}

// publish reads the flushed rows and sends one event per row. Reads are
// chunked so a very large dirty set stays under SQLite's variable limit and
// bounds the per-query allocation. An event is dropped when its row vanished,
// which only happens on team deletion.
func (w *statusWriter) publish(ctx context.Context, ids []string) {
	const chunk = 256
	for start := 0; start < len(ids); start += chunk {
		end := min(start+chunk, len(ids))
		rows, err := w.kernel.store.Q().ListAgentsByIDs(ctx, ids[start:end])
		if err != nil {
			w.kernel.log.Warn("publish agent status", "err", err)
			return
		}
		for _, row := range rows {
			w.kernel.publishRow(row)
		}
	}
}

func applyStatus(ctx context.Context, q *storedb.Queries, id string, update statusUpdate, now int64) error {
	if update.HasTool {
		return q.ApplyAgentToolStatus(ctx, storedb.ApplyAgentToolStatusParams{
			ID: id, Status: update.Status, CurrentTool: update.Tool, Increment: update.Increment, Now: now,
		})
	}
	return q.ApplyAgentStatus(ctx, storedb.ApplyAgentStatusParams{
		ID: id, Status: update.Status, Increment: update.Increment, Now: now,
	})
}
