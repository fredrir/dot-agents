package store_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func TestCompactionRoundTripUndoAndClear(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		for seq := int64(1); seq <= 6; seq++ {
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: "session", Seq: seq, TeamID: "team", AgentID: "a1", Role: "user",
				Origin: "", Body: `{"role":"user"}`, Now: seq,
			}); err != nil {
				return err
			}
		}
		return nil
	}))

	first := store.Compaction{
		Summary: "first summary", Marker: "identity and pins", FirstKeptSeq: 3, FirstKeptTime: 30,
		TokensBefore: 1_000, Messages: 6, CreatedAt: 100,
	}
	id, err := db.SaveCompaction(ctx, "session", first)
	require.NoError(t, err)
	require.Positive(t, id)

	loaded, found, err := db.LoadCompaction(ctx, "session")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, id, loaded.ID)
	require.Equal(t, "session", loaded.SessionID)
	require.Equal(t, "team", loaded.TeamID)
	require.Equal(t, first.Summary, loaded.Summary)
	require.Equal(t, first.Marker, loaded.Marker)
	require.Equal(t, first.FirstKeptSeq, loaded.FirstKeptSeq)
	require.Equal(t, first.FirstKeptTime, loaded.FirstKeptTime)
	require.Equal(t, first.TokensBefore, loaded.TokensBefore)
	require.Equal(t, first.Messages, loaded.Messages)
	require.Equal(t, first.CreatedAt, loaded.CreatedAt)

	second := first
	second.Summary = "second summary"
	second.FirstKeptSeq = 5
	second.FirstKeptTime = 50
	second.TokensBefore = 2_000
	_, err = db.SaveCompaction(ctx, "session", second)
	require.NoError(t, err)
	loaded, found, err = db.LoadCompaction(ctx, "session")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "second summary", loaded.Summary)

	// Undo walks back one boundary at a time.
	loaded, found, err = db.UndoCompaction(ctx, "session")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "first summary", loaded.Summary)
	require.Equal(t, int64(3), loaded.FirstKeptSeq)

	_, found, err = db.UndoCompaction(ctx, "session")
	require.NoError(t, err)
	require.False(t, found)
	_, found, err = db.LoadCompaction(ctx, "session")
	require.NoError(t, err)
	require.False(t, found)

	// Clear removes every record, which rewind uses when it moves back into the
	// summarized region.
	_, err = db.SaveCompaction(ctx, "session", first)
	require.NoError(t, err)
	_, err = db.SaveCompaction(ctx, "session", second)
	require.NoError(t, err)
	require.NoError(t, db.ClearCompactions(ctx, "session"))
	_, found, err = db.LoadCompaction(ctx, "session")
	require.NoError(t, err)
	require.False(t, found)
}

func TestSaveCompactionRequiresATranscriptSession(t *testing.T) {
	db := open(t)
	_, err := db.SaveCompaction(context.Background(), "missing", store.Compaction{Summary: "summary", FirstKeptSeq: 2})
	require.Error(t, err)

	_, err = db.SaveCompaction(context.Background(), "missing", store.Compaction{FirstKeptSeq: 2})
	require.ErrorContains(t, err, "summary")
}
