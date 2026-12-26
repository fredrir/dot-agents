package kernel

import (
	"context"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const statusFlushInterval = 150 * time.Millisecond

const (
	statusRetryDelay = 250 * time.Millisecond
	statusRetryMax   = 5 * time.Second
)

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

type statusWriter struct {
	kernel *Kernel

	mu         sync.Mutex
	dirty      map[string]statusUpdate
	timer      *time.Timer
	generation uint64
	stopped    bool
	retry      time.Duration

	flushMu sync.Mutex
}

func newStatusWriter(k *Kernel) *statusWriter {
	return &statusWriter{kernel: k, dirty: map[string]statusUpdate{}}
}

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

func (w *statusWriter) takeForSettle(id string) (statusUpdate, bool) {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()
	return w.take(id)
}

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

func (w *statusWriter) scheduleLocked(ctx context.Context, delay time.Duration) {
	w.generation++
	generation := w.generation
	w.timer = time.AfterFunc(delay, func() { w.flushTimer(ctx, generation) })
}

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
