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
		for _, group := range groupInbox(messages, delivered) {
			a.Submit(group.Message)
			seqs = append(seqs, group.seqs...)
		}
		if len(seqs) > 0 {
			a.report(ctx, a.host.AckInbox(ctx, seqs))
		}
	}
}

// inboxGroup collects messages of one kind from one sender. A burst of ten
// notices from the same child, or a run of updates from it, becomes one model
// message instead of ten. Different senders stay in separate messages so each
// keeps its Sender label in the transcript.
type inboxGroup struct {
	kind   string
	sender string
	seqs   []int64
	parts  []string
}

type inboxPull struct {
	llm.Message
	seqs []int64
}

// groupInbox groups one pull by kind and sender, keeps first-seen order and
// marks every included seq as delivered. seqs are in pull (database) order.
func groupInbox(messages []InboxMessage, delivered map[int64]bool) []inboxPull {
	groups := make([]inboxGroup, 0, len(messages))
	index := make(map[[2]string]int, len(messages))
	for _, message := range messages {
		if delivered[message.Seq] {
			continue
		}
		delivered[message.Seq] = true
		key := [2]string{message.Kind, message.Sender}
		at, ok := index[key]
		if !ok {
			at = len(groups)
			index[key] = at
			groups = append(groups, inboxGroup{kind: message.Kind, sender: message.Sender})
		}
		groups[at].seqs = append(groups[at].seqs, message.Seq)
		groups[at].parts = append(groups[at].parts, message.Parts...)
	}
	out := make([]inboxPull, 0, len(groups))
	for _, group := range groups {
		message := inboxMessage(InboxMessage{Kind: group.kind, Sender: group.sender, Parts: group.parts})
		out = append(out, inboxPull{Message: message, seqs: group.seqs})
	}
	return out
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
