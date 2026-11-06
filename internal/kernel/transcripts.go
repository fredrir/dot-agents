package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type TranscriptEntry struct {
	Seq     int64
	Message json.RawMessage
}

type messageHeader struct {
	Role   string `json:"role"`
	Origin string `json:"origin"`
}

// AppendTranscript stores opaque messages for a native session; the kernel only reads their role and origin.
func (k *Kernel) AppendTranscript(ctx context.Context, caller Caller, session string, messages []json.RawMessage) (int64, error) {
	session = strings.TrimSpace(session)
	if session == "" {
		return 0, domain.Errorf(domain.CodeInvalidArgument, "session required")
	}
	headers := make([]messageHeader, len(messages))
	for i, raw := range messages {
		if err := json.Unmarshal(raw, &headers[i]); err != nil || headers[i].Role == "" {
			return 0, domain.Errorf(domain.CodeInvalidArgument, "message %d: invalid", i)
		}
	}
	var last int64
	err := k.leasedTx(ctx, caller, func(q *storedb.Queries) error {
		if err := k.ownSession(ctx, q, session); err != nil {
			return err
		}
		seq, err := q.LastTranscriptSeq(ctx, session)
		if err != nil {
			return fmt.Errorf("transcript seq: %w", err)
		}
		now := k.nowMS()
		for i, raw := range messages {
			seq++
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: session, Seq: seq, TeamID: k.team, AgentID: caller.AgentID,
				Role: headers[i].Role, Origin: headers[i].Origin, Body: string(raw), Now: now,
			}); err != nil {
				return fmt.Errorf("append transcript: %w", err)
			}
		}
		last = seq
		return q.TouchTeam(ctx, storedb.TouchTeamParams{ID: k.team, Now: now})
	})
	return last, err
}

func (k *Kernel) ReadTranscript(ctx context.Context, caller Caller, session string, after int64) ([]TranscriptEntry, error) {
	if err := k.checkLease(ctx, caller); err != nil {
		return nil, err
	}
	rows, err := k.store.Q().ReadTranscript(ctx, storedb.ReadTranscriptParams{SessionID: session, TeamID: k.team, AfterSeq: after})
	if err != nil {
		return nil, fmt.Errorf("read transcript: %w", err)
	}
	entries := make([]TranscriptEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, TranscriptEntry{Seq: row.Seq, Message: json.RawMessage(row.Body)})
	}
	return entries, nil
}

func (k *Kernel) ownSession(ctx context.Context, q *storedb.Queries, session string) error {
	team, err := q.TranscriptTeam(ctx, session)
	switch {
	case store.NotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("transcript team: %w", err)
	case team != k.team:
		return domain.Errorf(domain.CodeUnauthorized, "session %s belongs to another team", session)
	default:
		return nil
	}
}
