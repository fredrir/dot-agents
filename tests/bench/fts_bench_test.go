package bench_test

// FTS5 transcript search benchmarks. The store API searches prose, tool calls
// and tool results across the whole ledger and ranks with bm25, so these
// numbers include the exact COUNT, the bounded ranking CTE, and the page fetch
// with snippets. The count runs concurrently with ranking; a cwd filter is an
// exact cwd_key token inside MATCH, not a join over every matched row.

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

// benchSeedFTS writes sessions*500 rows: "streamed" appears in every row,
// "needlemarker" in every hundredth, and a phrase/tool diff in every tenth.
func benchSeedFTS(tb testing.TB, db *store.Store, sessions int) {
	tb.Helper()
	ctx := context.Background()
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		for s := 0; s < sessions; s++ {
			session := fmt.Sprintf("fts-%04d", s)
			agent := session + "-agent"
			now := int64(s + 1)
			cwd := fmt.Sprintf("/work/search-%02d", s%8)
			if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: session, Cwd: cwd, Now: now}); err != nil {
				return err
			}
			if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
				ID: agent, TeamID: session, Description: "bench", Mode: "root", Status: "idle", Cwd: cwd, Now: now,
			}); err != nil {
				return err
			}
			for r := 1; r <= 500; r++ {
				role := "user"
				text := fmt.Sprintf("streamed row %d in session %s with alpha beta build output and code", r, session)
				if r%100 == 0 {
					text += " needlemarker"
				}
				body := fmt.Sprintf(`{"role":"user","parts":[{"kind":"text","text":%q}]}`, text)
				if r%10 == 0 {
					role = "tool"
					diff := fmt.Sprintf("--- a/file%d\n+++ b/file%d\n+streamed diff %d", r, r, r)
					if r%100 == 0 {
						diff += " needlemarker"
					}
					body = fmt.Sprintf(
						`{"role":"tool","parts":[{"kind":"toolResult","name":"read","text":%q,"summary":"streamed diff"}]}`,
						diff)
				}
				if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
					SessionID: session, Seq: int64(r), TeamID: session, AgentID: agent,
					Role: role, Origin: "", Body: body, Now: now*100000 + int64(r),
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
}

func benchOpenFTSStore(tb testing.TB, sessions int) *store.Store {
	tb.Helper()
	db, err := store.Open(tb.Context(), filepath.Join(tb.TempDir(), "state.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	benchSeedFTS(tb, db, sessions)
	return db
}

// BenchmarkStoreFTSSearch covers 10k and 100k rows with the common interactive
// query shapes. MaxRankedMatches caps the bm25 work at 10k matches, and the
// count overlaps ranking, so every shape stays under 50 ms at 100k rows.
func BenchmarkStoreFTSSearch(b *testing.B) {
	queries := []struct {
		name  string
		query store.SearchQuery
	}{
		{name: "common", query: store.SearchQuery{Text: "streamed", Limit: 50}},
		{name: "rare", query: store.SearchQuery{Text: "needlemarker", Limit: 50}},
		{name: "phrase", query: store.SearchQuery{Text: `"streamed row"`, Limit: 50}},
		{name: "filtered-cwd", query: store.SearchQuery{Text: "streamed", Cwd: "/work/search-00", Limit: 50}},
		{name: "phrase-filtered-cwd", query: store.SearchQuery{Text: `"streamed row"`, Cwd: "/work/search-00", Limit: 50}},
		{name: "no-match", query: store.SearchQuery{Text: "absentterm", Limit: 50}},
	}
	for _, size := range []struct {
		name     string
		sessions int
	}{
		{name: "10k", sessions: 20},
		{name: "100k", sessions: 200},
	} {
		b.Run(size.name, func(b *testing.B) {
			db := benchOpenFTSStore(b, size.sessions)
			ctx := context.Background()
			for _, tc := range queries {
				b.Run(tc.name, func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for b.Loop() {
						hits, total, err := db.SearchTranscripts(ctx, tc.query)
						if err != nil {
							b.Fatal(err)
						}
						benchSinkInt = total + len(hits)
					}
				})
			}
			b.Run("sessions", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					hits, err := db.SearchSessions(ctx, "streamed", 20)
					if err != nil {
						b.Fatal(err)
					}
					benchSinkInt = len(hits)
				}
			})
		})
	}
}
