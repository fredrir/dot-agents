package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	kindTask    = "task"
	kindMessage = "message"
	kindNotice  = "notice"
	kindUser    = "user"
	kindSystem  = "system"

	waitDefault = 30 * time.Second
	waitMin     = 10 * time.Second
	waitMax     = time.Hour
)

var revivingKinds = map[string]bool{kindMessage: true, kindUser: true, kindSystem: true, kindDialog: true}

type InboxMessage struct {
	Seq    int64
	Kind   string
	Sender string
	Parts  []string
}

func encodeParts(parts []string) (string, error) {
	encoded, err := json.Marshal(parts)
	if err != nil {
		return "", fmt.Errorf("encode message: %w", err)
	}
	return string(encoded), nil
}

func decodeParts(body string) ([]string, error) {
	var parts []string
	if err := json.Unmarshal([]byte(body), &parts); err != nil {
		return nil, fmt.Errorf("decode message: %w", err)
	}
	return parts, nil
}

func (k *Kernel) enqueue(ctx context.Context, recipient, sender, kind string, parts []string) error {
	_, err := k.enqueueSeq(ctx, recipient, sender, kind, parts)
	return err
}

func (k *Kernel) enqueueSeq(ctx context.Context, recipient, sender, kind string, parts []string) (int64, error) {
	body, err := encodeParts(parts)
	if err != nil {
		return 0, err
	}
	var seq int64
	now := k.nowMS()
	err = k.tx(ctx, func(q *storedb.Queries) error {
		var err error
		seq, err = q.InsertInbox(ctx, storedb.InsertInboxParams{
			TeamID: k.team, AgentID: recipient, SenderID: sender, Kind: kind, Body: body, Now: now,
		})
		if err != nil {
			return err
		}
		// The audit row commits with the message so a crash cannot leave one
		// without the other, and each enqueue costs one transaction. bytes and
		// parts make inbox growth measurable without decoding the body.
		return appendJournal(ctx, q, k.team, recipient, "inbox", map[string]any{
			"seq": seq, "kind": kind, "sender": sender, "bytes": len(body), "parts": len(parts),
		}, now)
	})
	if err != nil {
		return 0, fmt.Errorf("enqueue: %w", err)
	}
	if kind != kindTask {
		k.deliver(recipient, kind)
	}
	return seq, nil
}

// deliver wakes the recipient's bridge and waits, reviving a stopped child for kinds that start a turn.
func (k *Kernel) deliver(recipient, kind string) {
	k.signal(recipient)
	k.bus.Publish(Event{Kind: EventInbox, AgentID: recipient})
	if recipient == k.rootID {
		return
	}
	k.mu.Lock()
	live := k.live[recipient] != nil
	k.mu.Unlock()
	if !live && revivingKinds[kind] {
		k.schedule(recipient)
	}
}

func (k *Kernel) signal(agentID string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if ch, ok := k.signals[agentID]; ok {
		close(ch)
		delete(k.signals, agentID)
	}
}

func (k *Kernel) signalFor(agentID string) <-chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	ch, ok := k.signals[agentID]
	if !ok {
		ch = make(chan struct{})
		k.signals[agentID] = ch
	}
	return ch
}

func (k *Kernel) PullInbox(ctx context.Context, caller Caller) ([]InboxMessage, error) {
	if err := k.checkLease(ctx, caller); err != nil {
		return nil, err
	}
	rows, err := k.store.Q().ListPendingInboxWithSender(ctx, caller.AgentID)
	if err != nil {
		return nil, fmt.Errorf("pull inbox: %w", err)
	}
	messages := make([]InboxMessage, 0, len(rows))
	for _, row := range rows {
		if row.Kind == kindTask {
			continue
		}
		parts, err := decodeParts(row.Body)
		if err != nil {
			return nil, err
		}
		sender := ""
		if row.SenderID != "" && row.SenderFound != 0 {
			sender = domain.Address(row.SenderPath)
		}
		messages = append(messages, InboxMessage{Seq: row.Seq, Kind: row.Kind, Sender: sender, Parts: parts})
	}
	return messages, nil
}

func (k *Kernel) AckInbox(ctx context.Context, caller Caller, seqs []int64) error {
	if len(seqs) == 0 {
		return nil
	}
	now := k.nowMS()
	return k.leasedTx(ctx, caller, func(q *storedb.Queries) error {
		// Chunk the IN list so a large ack stays under SQLite's variable limit.
		const chunk = 256
		for start := 0; start < len(seqs); start += chunk {
			end := min(start+chunk, len(seqs))
			if _, err := q.MarkInboxDeliveredBatch(ctx, storedb.MarkInboxDeliveredBatchParams{
				AgentID: caller.AgentID, Seqs: seqs[start:end], Now: now,
			}); err != nil {
				return fmt.Errorf("ack inbox: %w", err)
			}
		}
		return nil
	})
}

func (k *Kernel) markDelivered(ctx context.Context, agentID string, seq int64) bool {
	err := k.tx(ctx, func(q *storedb.Queries) error {
		_, err := q.MarkInboxDelivered(ctx, storedb.MarkInboxDeliveredParams{AgentID: agentID, Seq: seq, Now: k.nowMS()})
		return err
	})
	if err != nil {
		k.log.Warn("mark delivered", "agent", agentID, "seq", seq, "err", err)
		return false
	}
	return true
}

func waitDuration(timeoutMS *int64) (time.Duration, error) {
	if timeoutMS == nil {
		return waitDefault, nil
	}
	duration := time.Duration(*timeoutMS) * time.Millisecond
	if duration < waitMin || duration > waitMax {
		return 0, domain.Errorf(domain.CodeWaitInvalidTimeout, "timeout_ms must be an integer from 10000 through 3600000")
	}
	return duration, nil
}

// waitForInput persists a wait row and returns whether input is pending; false means it timed out.
func (k *Kernel) waitForInput(ctx context.Context, caller Caller, callID string, timeout time.Duration) (bool, error) {
	baseline, err := k.store.Q().MaxInboxSeq(ctx, caller.AgentID)
	if err != nil {
		return false, fmt.Errorf("wait baseline: %w", err)
	}
	deadline := k.now().Add(timeout)
	var waitID int64
	err = k.leasedTx(ctx, caller, func(q *storedb.Queries) error {
		waitID, err = q.InsertWait(ctx, storedb.InsertWaitParams{
			AgentID: caller.AgentID, LeaseEpoch: caller.Epoch, CallID: callID, Deadline: deadline.UnixMilli(), Now: k.nowMS(),
		})
		return err
	})
	if err != nil {
		return false, err
	}
	pending, outcome, err := k.awaitInput(ctx, caller.AgentID, baseline, deadline)
	resolveErr := k.tx(context.WithoutCancel(ctx), func(q *storedb.Queries) error {
		_, err := q.ResolveWait(ctx, storedb.ResolveWaitParams{ID: waitID, Outcome: outcome, Now: k.nowMS()})
		return err
	})
	if err == nil && resolveErr != nil {
		k.log.Warn("resolve wait", "agent", caller.AgentID, "err", resolveErr)
	}
	return pending, err
}

func (k *Kernel) awaitInput(ctx context.Context, agentID string, baseline int64, deadline time.Time) (bool, string, error) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		woken := k.signalFor(agentID)
		pending, err := k.store.Q().HasInputSince(ctx, storedb.HasInputSinceParams{AgentID: agentID, After: baseline})
		if err != nil {
			return false, "error", fmt.Errorf("wait: %w", err)
		}
		if pending {
			return true, "input", nil
		}
		select {
		case <-woken:
		case <-timer.C:
			return false, "timeout", nil
		case <-ctx.Done():
			return false, "cancelled", ctx.Err()
		case <-k.lifetime.Done():
			return false, "interrupted", domain.Errorf(domain.CodeUnavailable, "wait_agent ended because the kernel stopped")
		}
	}
}
