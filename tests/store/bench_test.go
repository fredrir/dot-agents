package store_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

// benchOpenStore opens a fresh migrated SQLite database in the test temp dir.
// Sink prevents the compiler from discarding query results.
var benchStoreSinkInt int

func benchOpenStore(tb testing.TB) *store.Store {
	tb.Helper()
	db, err := store.Open(context.Background(), filepath.Join(tb.TempDir(), "state.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	return db
}

func benchJSONBody(role, text string) string {
	return fmt.Sprintf(`{"role":%q,"parts":[{"kind":"text","text":%q}]}`, role, text)
}

// Seeded row counts shared by the store benchmarks and their smoke test.
const (
	benchSeedTeams                = 1000
	benchSeedSearchRowsPerSession = 500
)

// benchSeedConversations creates benchSeedTeams conversations, each with an opener,
// assistant reply, follow-up user message and tool row. Every third team also
// gets a summary containing "needle"; every fifth opener does too.
func benchSeedConversations(tb testing.TB, db *store.Store) {
	tb.Helper()
	ctx := context.Background()
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		for i := 0; i < benchSeedTeams; i++ {
			id := fmt.Sprintf("team-%04d", i)
			now := int64(i + 1)
			if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{
				ID: id, Cwd: fmt.Sprintf("/work/project-%02d", i%8), Now: now,
			}); err != nil {
				return err
			}
			if err := q.RenameTeam(ctx, storedb.RenameTeamParams{
				ID: id, Name: fmt.Sprintf("Conversation %04d", i),
			}); err != nil {
				return err
			}
			if i == 0 {
				// Transcript rows reference an agent; one shared bench agent is
				// enough for the conversation queries.
				if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
					ID: "a1", TeamID: id, Description: "bench", Mode: "root", Status: "idle", Cwd: "/", Now: 1,
				}); err != nil {
					return err
				}
			}
			if i%3 == 0 {
				if err := q.SetTeamSummary(ctx, storedb.SetTeamSummaryParams{
					ID: id, Summary: fmt.Sprintf("summary with needle for team %04d", i),
				}); err != nil {
					return err
				}
			}
			opener := fmt.Sprintf("opener %04d about the benchmark fixture", i)
			if i%5 == 0 {
				opener += " with needle"
			}
			messages := []struct {
				role, origin, body string
			}{
				{"user", "", benchJSONBody("user", opener)},
				{"assistant", "", benchJSONBody("assistant", "first assistant reply")},
				{"user", "", benchJSONBody("user", "follow-up question")},
				{"tool", "", `{"role":"tool","parts":[]}`},
			}
			for seq, message := range messages {
				if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
					SessionID: id, Seq: int64(seq + 1), TeamID: id, AgentID: "a1",
					Role: message.role, Origin: message.origin, Body: message.body, Now: now,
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

func benchSeedTranscript(tb testing.TB, db *store.Store, session string, rows int) {
	tb.Helper()
	ctx := context.Background()
	agent := session + "-agent"
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: session, Cwd: "/", Now: 1}); err != nil {
			return err
		}
		if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: agent, TeamID: session, Description: "bench", Mode: "root", Status: "idle", Cwd: "/", Now: 1,
		}); err != nil {
			return err
		}
		for seq := 1; seq <= rows; seq++ {
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: session, Seq: int64(seq), TeamID: session, AgentID: agent,
				Role: "user", Origin: "", Body: benchJSONBody("user", fmt.Sprintf("row %d", seq)), Now: int64(seq),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
}

// BenchmarkStoreListConversationsPage queries the most recent 50 of 1000
// conversations with four transcript rows each.
func BenchmarkStoreListConversationsPage(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedConversations(b, db)
	ctx := context.Background()
	params := storedb.ListConversationsPageParams{Limit: 50, Offset: 0}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rows, err := db.Q().ListConversationsPage(ctx, params)
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = len(rows)
	}
}

// BenchmarkStoreListConversationsPageSearch runs the same page with a LIKE
// search over names, summaries and every user opener.
func BenchmarkStoreListConversationsPageSearch(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedConversations(b, db)
	ctx := context.Background()
	params := storedb.ListConversationsPageParams{Search: "needle", Limit: 50, Offset: 0}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rows, err := db.Q().ListConversationsPage(ctx, params)
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = len(rows)
	}
}

// BenchmarkStoreCountConversations measures the count that backs picker paging.
func BenchmarkStoreCountConversations(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedConversations(b, db)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		total, err := db.Q().CountConversations(ctx, storedb.CountConversationsParams{})
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = int(total)
	}
}

// BenchmarkStoreTranscriptAppend measures one committed transcript insert.
func BenchmarkStoreTranscriptAppend(b *testing.B) {
	db := benchOpenStore(b)
	ctx := context.Background()
	if err := db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: "append", Cwd: "/", Now: 1}); err != nil {
			return err
		}
		return q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: "append-agent", TeamID: "append", Description: "bench", Mode: "root", Status: "idle", Cwd: "/", Now: 1,
		})
	}); err != nil {
		b.Fatal(err)
	}
	body := benchJSONBody("user", "streamed append row")
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		if err := db.Q().AppendTranscript(ctx, storedb.AppendTranscriptParams{
			SessionID: "append", Seq: int64(i + 1), TeamID: "append", AgentID: "append-agent",
			Role: "user", Origin: "", Body: body, Now: int64(i + 1),
		}); err != nil {
			b.Fatal(err)
		}
		i++
	}
}

// BenchmarkStoreTranscriptRead reads 1000 rows of one session.
func BenchmarkStoreTranscriptRead(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedTranscript(b, db, "read", 1000)
	ctx := context.Background()
	params := storedb.ReadTranscriptParams{SessionID: "read", TeamID: "read", AfterSeq: 0}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rows, err := db.Q().ReadTranscript(ctx, params)
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = len(rows)
	}
}

// BenchmarkStoreLastTranscriptSeq measures the max(seq) lookup used before
// every append.
func BenchmarkStoreLastTranscriptSeq(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedTranscript(b, db, "read", 1000)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		seq, err := db.Q().LastTranscriptSeq(ctx, "read")
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = int(seq)
	}
}

// TestBenchStoreSmoke exercises one pass of each seeded store query so normal
// `go test` runs catch schema or query regressions.
func TestBenchStoreSmoke(t *testing.T) {
	db := benchOpenStore(t)
	benchSeedConversations(t, db)
	ctx := context.Background()
	rows, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{Limit: 50})
	if err != nil || len(rows) != 50 {
		t.Fatalf("page rows=%d err=%v", len(rows), err)
	}
	search, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{Search: "needle", Limit: 50})
	if err != nil || len(search) == 0 {
		t.Fatalf("search rows=%d err=%v", len(search), err)
	}
	if _, err := db.Q().CountConversations(ctx, storedb.CountConversationsParams{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Q().AppendTranscript(ctx, storedb.AppendTranscriptParams{
		SessionID: "team-0000", Seq: 5, TeamID: "team-0000", AgentID: "a1",
		Role: "user", Body: benchJSONBody("user", "smoke"), Now: 1,
	}); err != nil {
		t.Fatal(err)
	}
	benchSeedTranscript(t, db, "read", 1000)
	read, err := db.Q().ReadTranscript(ctx, storedb.ReadTranscriptParams{SessionID: "read", TeamID: "read"})
	if err != nil || len(read) != 1000 {
		t.Fatalf("read rows=%d err=%v", len(read), err)
	}
	if seq, err := db.Q().LastTranscriptSeq(ctx, "read"); err != nil || seq != 1000 {
		t.Fatalf("last seq=%d err=%v", seq, err)
	}
}

// benchSeedSearchRows creates sessions*rowsPerSession transcript rows with a
// shared term ("streamed") in every row, a rare term ("needlemarker") in every
// hundredth row, and tool-result diffs in every tenth row.
func benchSeedSearchRows(tb testing.TB, db *store.Store, sessions int) {
	tb.Helper()
	ctx := context.Background()
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		for s := 0; s < sessions; s++ {
			session := fmt.Sprintf("search-%04d", s)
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
			for r := 1; r <= benchSeedSearchRowsPerSession; r++ {
				seq := int64(r)
				role := "user"
				var body string
				text := fmt.Sprintf("streamed row %d in session %s with build output and code", r, session)
				if r%100 == 0 {
					text += " needlemarker"
				}
				if r%10 == 0 {
					role = "tool"
					diff := fmt.Sprintf("--- a/file%d\n+++ b/file%d\n+streamed diff %d", r, r, r)
					if r%100 == 0 {
						diff += " needlemarker"
					}
					body = fmt.Sprintf(`{"role":"tool","parts":[{"kind":"toolResult","name":"read","text":%q,"summary":"streamed diff"}]}`, diff)
				} else {
					body = benchJSONBody(role, text)
				}
				if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
					SessionID: session, Seq: seq, TeamID: session, AgentID: agent,
					Role: role, Origin: "", Body: body, Now: now*100000 + seq,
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

// BenchmarkStoreSearchTranscripts100k searches a 100k-row ledger for a term
// that matches every row and returns the first page plus the total count.
func BenchmarkStoreSearchTranscripts100k(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedSearchRows(b, db, 200)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "streamed", Limit: 50})
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = total + len(hits)
	}
}

// BenchmarkStoreSearchTranscripts100kRare searches the same ledger for a term
// in every hundredth row, the common interactive case.
func BenchmarkStoreSearchTranscripts100kRare(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedSearchRows(b, db, 200)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needlemarker", Limit: 50})
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = total + len(hits)
	}
}

// BenchmarkStoreSearchSessions100k groups the 100k-row ledger into its
// conversations.
func BenchmarkStoreSearchSessions100k(b *testing.B) {
	db := benchOpenStore(b)
	benchSeedSearchRows(b, db, 200)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hits, err := db.SearchSessions(ctx, "streamed", 20)
		if err != nil {
			b.Fatal(err)
		}
		benchStoreSinkInt = len(hits)
	}
}

// TestBenchStoreSearchSmoke checks the FTS fixture and both search entry
// points on a smaller 10k-row ledger so normal test runs exercise them.
func TestBenchStoreSearchSmoke(t *testing.T) {
	db := benchOpenStore(t)
	benchSeedSearchRows(t, db, 20)
	ctx := context.Background()

	hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needlemarker", Limit: 10})
	if err != nil || total != 100 || len(hits) != 10 {
		t.Fatalf("rare search total=%d rows=%d err=%v", total, len(hits), err)
	}
	hits, total, err = db.SearchTranscripts(ctx, store.SearchQuery{Text: "streamed", Limit: 50, Cwd: "/work/search-00"})
	if err != nil || total == 0 || len(hits) != 50 {
		t.Fatalf("common search total=%d rows=%d err=%v", total, len(hits), err)
	}
	sessions, err := db.SearchSessions(ctx, "streamed", 10)
	if err != nil || len(sessions) != 10 {
		t.Fatalf("session search rows=%d err=%v", len(sessions), err)
	}
	if sessions[0].Hits == 0 || sessions[0].BestSessionID == "" {
		t.Fatalf("session search hit=%+v", sessions[0])
	}
}
