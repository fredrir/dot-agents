package agent

import (
	"context"
	"errors"
	"time"

	"github.com/fredrir/dot-agents/internal/llm"
)

const inboxRetry = time.Second

// deliver turns kernel inbox messages into queued input, acking only what reached the queue.
func (a *Agent) deliver(ctx context.Context) {
	delivered := map[int64]bool{}
	for {
		err := a.host.WaitInbox(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, ErrLost):
			a.fail(err)
			return
		case err != nil:
			a.log.Warn("inbox wait", "err", err)
			if !sleep(ctx, inboxRetry) {
				return
			}
			continue
		}
		messages, err := a.host.PullInbox(ctx)
		if err != nil {
			a.report(ctx, err)
			continue
		}
		var seqs []int64
		for _, message := range messages {
			if delivered[message.Seq] {
				continue
			}
			a.Submit(inboxMessage(message))
			delivered[message.Seq] = true
			seqs = append(seqs, message.Seq)
		}
		if len(seqs) > 0 {
			a.report(ctx, a.host.AckInbox(ctx, seqs))
		}
	}
}

func inboxMessage(message InboxMessage) llm.Message {
	parts := make([]llm.Part, 0, len(message.Parts))
	for _, text := range message.Parts {
		parts = append(parts, llm.Part{Kind: llm.PartText, Text: text})
	}
	return llm.Message{Role: llm.RoleUser, Origin: llm.Origin(message.Kind), Sender: message.Sender, Parts: parts}
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
