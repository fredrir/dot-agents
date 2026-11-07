package store_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func appendTestTranscript(t *testing.T, db *store.Store, session string, seqs int) {
	t.Helper()
	require.NoError(t, db.Tx(context.Background(), func(q *storedb.Queries) error {
		for seq := 1; seq <= seqs; seq++ {
			if err := q.AppendTranscript(context.Background(), storedb.AppendTranscriptParams{
				SessionID: session, Seq: int64(seq), TeamID: "team", AgentID: "a1",
				Role: "user", Origin: "", Body: `{"role":"user","parts":[]}`, Now: int64(seq),
			}); err != nil {
				return err
			}
		}
		return nil
	}))
}

func TestTruncateTranscriptDeletesRowsAfterSeq(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	appendTestTranscript(t, db, "s1", 5)
	appendTestTranscript(t, db, "s2", 2)

	require.NoError(t, db.TruncateTranscript(ctx, "s1", 3))
	rows, err := db.Q().ReadTranscript(ctx, storedb.ReadTranscriptParams{SessionID: "s1", TeamID: "team", AfterSeq: 0})
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.Equal(t, int64(3), rows[2].Seq)
	last, err := db.Q().LastTranscriptSeq(ctx, "s1")
	require.NoError(t, err)
	require.Equal(t, int64(3), last)

	other, err := db.Q().ReadTranscript(ctx, storedb.ReadTranscriptParams{SessionID: "s2", TeamID: "team", AfterSeq: 0})
	require.NoError(t, err)
	require.Len(t, other, 2, "other sessions are untouched")

	require.NoError(t, db.TruncateTranscript(ctx, "s1", 0))
	rows, err = db.Q().ReadTranscript(ctx, storedb.ReadTranscriptParams{SessionID: "s1", TeamID: "team", AfterSeq: 0})
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestTruncateTranscriptValidatesInput(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	require.Error(t, db.TruncateTranscript(ctx, "", 1))
	require.Error(t, db.TruncateTranscript(ctx, "s1", -1))
	require.NoError(t, db.TruncateTranscript(ctx, "missing", 0), "deleting nothing is fine")
}
