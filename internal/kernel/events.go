package kernel

import (
	"context"
	"time"
)

const collect = 50 * time.Millisecond

type Update struct {
	Messages []string
	Workers  []Worker
}

type Worker struct {
	Name         string
	Status       Status
	Tool         string
	Turns        int
	InputTokens  int64
	OutputTokens int64
}

func (k *Kernel) Follow(ctx context.Context, send func(Update) error) error {
	for {
		k.mu.Lock()
		var update Update
		if len(k.lead.inbox) > 0 && !k.lead.waiting {
			update.Messages, k.lead.inbox = k.lead.inbox, nil
			k.lead.status = Running
		}
		for _, a := range k.agents[1:] {
			update.Workers = append(update.Workers, Worker{a.name, a.status, a.tool, a.turns, a.input, a.output})
		}
		changed := k.changed
		k.mu.Unlock()
		if err := send(update); err != nil {
			return err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil
		case <-k.ctx.Done():
			return nil
		}
		time.Sleep(collect)
	}
}
