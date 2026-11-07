package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fredrir/dot-agents/internal/store/storedb"
)

// Compaction is one persisted context compaction. The transcript stays
// append-only; Summary replaces every message before FirstKeptSeq (1-based) in
// the model-facing context. Marker carries the identity/pin notice that was
// prepended to the summary, so resuming does not need to journal it again.
type Compaction struct {
	ID            int64
	SessionID     string
	TeamID        string
	Summary       string
	Marker        string
	FirstKeptSeq  int64
	FirstKeptTime int64
	TokensBefore  int64
	Messages      int64
	CreatedAt     int64
}

// SaveCompaction appends a compaction record for a session. The team is read
// from the session's transcript rows, which always exist before compaction
// because the agent loads its history from them.
func (s *Store) SaveCompaction(ctx context.Context, session string, record Compaction) (int64, error) {
	if session == "" {
		return 0, errors.New("compaction session required")
	}
	if record.Summary == "" {
		return 0, errors.New("compaction summary required")
	}
	if record.FirstKeptSeq < 0 {
		return 0, fmt.Errorf("compaction first kept seq %d must not be negative", record.FirstKeptSeq)
	}
	team, err := s.q.TranscriptTeam(ctx, session)
	if err != nil {
		return 0, fmt.Errorf("compaction transcript team: %w", err)
	}
	created := record.CreatedAt
	if created == 0 {
		created = time.Now().UnixMilli()
	}
	id, err := s.q.InsertCompaction(ctx, storedb.InsertCompactionParams{
		SessionID: session, TeamID: team, Summary: record.Summary, Marker: record.Marker,
		FirstKeptSeq: record.FirstKeptSeq, FirstKeptTime: record.FirstKeptTime,
		TokensBefore: record.TokensBefore, Messages: record.Messages, CreatedAt: created,
	})
	if err != nil {
		return 0, fmt.Errorf("insert compaction: %w", err)
	}
	return id, nil
}

// LoadCompaction returns the newest compaction for a session, if any.
func (s *Store) LoadCompaction(ctx context.Context, session string) (Compaction, bool, error) {
	if session == "" {
		return Compaction{}, false, nil
	}
	row, err := s.q.LatestCompaction(ctx, session)
	if errors.Is(err, sql.ErrNoRows) {
		return Compaction{}, false, nil
	}
	if err != nil {
		return Compaction{}, false, fmt.Errorf("latest compaction: %w", err)
	}
	return compactionFromRow(row), true, nil
}

// UndoCompaction drops the newest compaction and returns the one before it, so
// repeated undo walks back through earlier summary boundaries.
func (s *Store) UndoCompaction(ctx context.Context, session string) (Compaction, bool, error) {
	if session == "" {
		return Compaction{}, false, nil
	}
	if _, err := s.q.DeleteLatestCompaction(ctx, session); err != nil {
		return Compaction{}, false, fmt.Errorf("delete compaction: %w", err)
	}
	return s.LoadCompaction(ctx, session)
}

// ClearCompactions removes every compaction record for a session, used when a
// rewind moves back into the summarized region.
func (s *Store) ClearCompactions(ctx context.Context, session string) error {
	if session == "" {
		return nil
	}
	if _, err := s.q.DeleteAllCompactions(ctx, session); err != nil {
		return fmt.Errorf("clear compactions: %w", err)
	}
	return nil
}

func compactionFromRow(row storedb.SessionCompaction) Compaction {
	return Compaction{
		ID: row.ID, SessionID: row.SessionID, TeamID: row.TeamID, Summary: row.Summary,
		Marker: row.Marker, FirstKeptSeq: row.FirstKeptSeq, FirstKeptTime: row.FirstKeptTime,
		TokensBefore: row.TokensBefore, Messages: row.Messages, CreatedAt: row.CreatedAt,
	}
}
