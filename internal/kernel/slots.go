package kernel

import "slices"

// Only as many workers as there are slots may call models at the same time. Free slots go to
// workers in the order they asked. All of this must be called with k.mu held.

func (k *Kernel) requestSlot(a *agent) {
	if a.hasSlot || slices.Contains(k.queue, a) {
		return
	}
	k.queue = append(k.queue, a)
	k.grantSlots()
}

// takeSlot is for work that has already started. It gives a slot even if none is free.
func (k *Kernel) takeSlot(a *agent) {
	if a.hasSlot {
		return
	}
	k.leaveQueue(a)
	a.hasSlot = true
	k.free--
}

// releaseSlot gives up the slot, or the place in the queue.
func (k *Kernel) releaseSlot(a *agent) {
	k.leaveQueue(a)
	if a.hasSlot {
		a.hasSlot = false
		k.free++
		k.grantSlots()
	}
}

func (k *Kernel) leaveQueue(a *agent) {
	k.queue = slices.DeleteFunc(k.queue, func(queued *agent) bool { return queued == a })
}

func (k *Kernel) grantSlots() {
	for k.free > 0 && len(k.queue) > 0 {
		k.queue[0].hasSlot = true
		k.queue = k.queue[1:]
		k.free--
		k.signal()
	}
}
