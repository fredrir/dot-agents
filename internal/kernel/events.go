package kernel

import (
	"context"
	"time"
)

const collect = 50 * time.Millisecond

type Update struct {
	Messages []Message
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
	for first := true; ; first = false {
		k.mu.Lock()
		var update Update
		if len(k.lead.Inbox) > 0 && !k.lead.waiting {
			update.Messages, k.lead.Inbox = k.lead.Inbox, nil
			if !first { // What an earlier kernel left starts no turn.
				k.lead.Status = Running
			}
		}
		for _, a := range k.agents[1:] {
			update.Workers = append(update.Workers, Worker{a.Name, a.Status, a.tool, a.turns, a.input, a.output})
		}
		changed := k.changed
		k.mu.Unlock()
		err := send(update)
		k.mu.Lock()
		if err != nil {
			k.lead.Inbox = append(update.Messages, k.lead.Inbox...)
		}
		k.save() // Only now do the messages count as delivered.
		k.mu.Unlock()
		if err != nil {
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
