package store

import (
	"context"
	"errors"
	"fmt"
)

// TruncateTranscript deletes every transcript row of sessionID whose seq is
// greater than afterSeq. It is used by rewind, which keeps the messages at or
// before a checkpoint. Messages appended afterwards reuse the freed seqs,
// because the kernel allocates the next seq from MAX(seq).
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
