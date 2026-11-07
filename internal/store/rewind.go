package store

import (
	"context"
	"errors"
	"fmt"
)

func (s *Store) TruncateTranscript(ctx context.Context, sessionID string, afterSeq int64) error {
	if sessionID == "" {
		return errors.New("transcript session required")
	}
	if afterSeq < 0 {
		return fmt.Errorf("transcript after seq %d must not be negative", afterSeq)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM transcripts WHERE session_id = ? AND seq > ?`, sessionID, afterSeq); err != nil {
		return fmt.Errorf("truncate transcript %s after %d: %w", sessionID, afterSeq, err)
	}
	return nil
}
