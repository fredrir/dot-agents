package kernel

import (
	"context"
	"slices"
)

// Only as many workers as there are slots may call models at the same time. Free slots go to
// workers in the order they asked.

// requestSlot must be called with k.mu held.
func (k *Kernel) requestSlot(a *agent) {
	if a.slot != nil {
		return
	}
	a.slot = make(chan struct{})
	k.queue = append(k.queue, a)
	k.grantSlots()
}

func (k *Kernel) grantSlots() {
	for k.free > 0 && len(k.queue) > 0 {
		k.free--
		close(k.queue[0].slot)
		k.queue = k.queue[1:]
	}
}

// acquireSlot waits until the worker may call models. It returns at once if it already may.
func (k *Kernel) acquireSlot(ctx context.Context, a *agent) bool {
	k.mu.Lock()
	k.requestSlot(a)
	granted := a.slot
	k.mu.Unlock()
	select {
	case <-granted:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// releaseSlot gives the slot back, or the place in the queue.
func (k *Kernel) releaseSlot(a *agent) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if a.slot == nil {
		return
	}
	a.slot = nil
	if i := slices.Index(k.queue, a); i >= 0 {
		k.queue = slices.Delete(k.queue, i, i+1)
		return
	}
	k.free++
	k.grantSlots()
}
