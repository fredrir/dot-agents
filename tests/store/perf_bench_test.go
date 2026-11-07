package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

// perfSeedTeam inserts a team, its root agent and n children for benchmarks.
func perfSeedTeam(tb testing.TB, db *store.Store, n int) (root, team string) {
	tb.Helper()
	ctx := context.Background()
	team = "perf-team"
	root = "perf-root"
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: team, Cwd: "/work", Now: 1}); err != nil {
			return err
		}
		if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: root, TeamID: team, Name: "", Path: "", Description: "root", Mode: "root",
			Status: "idle", Cwd: "/work", Now: 1,
		}); err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("worker-%03d", i)
			if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
				ID: fmt.Sprintf("perf-%04d", i), TeamID: team, ParentID: sql.NullString{String: root, Valid: true},
				Name: name, Path: name, Description: "child", Depth: 1, Mode: "normal",
				Status: "idle", Cwd: "/work", Now: int64(i + 2),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return root, team
}

// BenchmarkStoreStatusBatch applies 20 coalesced agent status updates in one
// transaction, mirroring one kernel flush.
func BenchmarkStoreStatusBatch(b *testing.B) {
	db := benchOpenStore(b)
	_, team := perfSeedTeam(b, db, 20)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := db.Tx(ctx, func(q *storedb.Queries) error {
			for j := 0; j < 20; j++ {
				if err := q.ApplyAgentToolStatus(ctx, storedb.ApplyAgentToolStatusParams{
					ID: fmt.Sprintf("perf-%04d", j), Status: "running", CurrentTool: "bash", Increment: 1, Now: int64(i),
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	_ = team
}

// BenchmarkStoreStatusPerAgent is the old shape: one transaction per event.
func BenchmarkStoreStatusPerAgent(b *testing.B) {
	db := benchOpenStore(b)
	perfSeedTeam(b, db, 20)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 20; j++ {
			err := db.Tx(ctx, func(q *storedb.Queries) error {
				return q.ApplyAgentToolStatus(ctx, storedb.ApplyAgentToolStatusParams{
					ID: fmt.Sprintf("perf-%04d", j), Status: "running", CurrentTool: "bash", Increment: 1, Now: int64(i),
				})
			})
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}

// perfSeedInbox queues n messages for the root from distinct child senders.
func perfSeedInbox(tb testing.TB, db *store.Store, root, team string, n int) {
	tb.Helper()
	ctx := context.Background()
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		for i := 0; i < n; i++ {
			sender := fmt.Sprintf("perf-%04d", i%20)
			if _, err := q.InsertInbox(ctx, storedb.InsertInboxParams{
				TeamID: team, AgentID: root, SenderID: sender, Kind: "message",
				Body: fmt.Sprintf(`["message %d"]`, i), Now: int64(i),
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

// BenchmarkPullInboxJoin is the current one-query pull that joins sender
// addresses.
func BenchmarkPullInboxJoin(b *testing.B) {
	db := benchOpenStore(b)
	root, team := perfSeedTeam(b, db, 20)
	perfSeedInbox(b, db, root, team, 50)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := db.Q().ListPendingInboxWithSender(ctx, root)
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != 50 {
			b.Fatalf("got %d rows", len(rows))
		}
	}
}

// BenchmarkPullInboxNPlusOne models the previous pull: one inbox query plus one
// agent lookup per message to resolve the sender address.
func BenchmarkPullInboxNPlusOne(b *testing.B) {
	db := benchOpenStore(b)
	root, team := perfSeedTeam(b, db, 20)
	perfSeedInbox(b, db, root, team, 50)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := db.Q().ListPendingInbox(ctx, root)
		if err != nil {
			b.Fatal(err)
		}
		for _, row := range rows {
			if _, err := db.Q().GetAgent(ctx, row.SenderID); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkJournalAppend measures one audit row per transaction.
func BenchmarkJournalAppend(b *testing.B) {
	db := benchOpenStore(b)
	_, team := perfSeedTeam(b, db, 1)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := db.Tx(ctx, func(q *storedb.Queries) error {
			return q.AppendJournal(ctx, storedb.AppendJournalParams{
				TeamID: team, AgentID: "perf-root", Now: int64(i), Kind: "inbox", Data: `{"seq":1}`,
			})
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkJournalAppendBatch appends ten audit rows inside one transaction,
// the shape used by task and inbox paths.
func BenchmarkJournalAppendBatch(b *testing.B) {
	db := benchOpenStore(b)
	_, team := perfSeedTeam(b, db, 1)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := db.Tx(ctx, func(q *storedb.Queries) error {
			for j := 0; j < 10; j++ {
				if err := q.AppendJournal(ctx, storedb.AppendJournalParams{
					TeamID: team, AgentID: "perf-root", Now: int64(i), Kind: "inbox", Data: `{"seq":1}`,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkListAgents100 measures the tree query behind Snapshot.
func BenchmarkListAgents100(b *testing.B) {
	db := benchOpenStore(b)
	_, team := perfSeedTeam(b, db, 100)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := db.Q().ListAgents(ctx, team)
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != 101 {
			b.Fatalf("got %d rows", len(rows))
		}
	}
}

// TestHotQueryPlansUseIndexes guards the migration that keeps the kernel's hot
// reads off full table scans and out of temporary sort trees.
func TestHotQueryPlansUseIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	root, team := perfSeedTeam(t, db, 100)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()

	cases := []struct {
		name    string
		query   string
		args    []any
		index   string
		ordered bool
	}{
		{
			name: "ListAgents", index: "agents_team_order", ordered: true,
			query: "SELECT * FROM agents WHERE team_id = ? ORDER BY depth, created_at, path", args: []any{team},
		},
		{
			name: "ListResumePending", index: "agents_resume_pending", ordered: true,
			query: "SELECT * FROM agents WHERE team_id = ? AND resume_pending = 1 ORDER BY depth, created_at", args: []any{team},
		},
		{
			name: "MaxInboxSeq", index: "inbox_agent_seq",
			query: "SELECT MAX(seq) FROM inbox WHERE agent_id = ?", args: []any{root},
		},
		{
			name: "ListPendingInbox", index: "inbox_pending", ordered: true,
			query: "SELECT * FROM inbox WHERE agent_id = ? AND delivered_at IS NULL ORDER BY seq", args: []any{root},
		},
		{
			name: "LatestInterruptedWait", index: "waits_agent",
			query: "SELECT * FROM waits WHERE agent_id = ? AND outcome = 'interrupted' ORDER BY id DESC LIMIT 1", args: []any{root},
		},
		{
			name: "ListInterruptedWaits", index: "waits_agent",
			query: "SELECT agent_id, CAST(MAX(created_at) AS INTEGER) AS latest FROM waits " +
				"WHERE outcome = 'interrupted' AND agent_id IN (SELECT id FROM agents WHERE team_id = ?) GROUP BY agent_id",
			args: []any{team},
		},
		{
			name: "ListJournal", index: "journal_agent", ordered: true,
			query: "SELECT * FROM journal WHERE agent_id = ? ORDER BY seq", args: []any{root},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := perfQueryPlan(t, raw, tc.query, tc.args...)
			t.Log(plan)
			if !strings.Contains(plan, "USING INDEX "+tc.index) && !strings.Contains(plan, "USING COVERING INDEX "+tc.index) {
				t.Errorf("plan does not use %s:\n%s", tc.index, plan)
			}
			if strings.Contains(plan, "SCAN ") && !strings.Contains(plan, "USING") {
				t.Errorf("plan still scans:\n%s", plan)
			}
			if tc.ordered && strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
				t.Errorf("plan still sorts:\n%s", plan)
			}
		})
	}
}

func perfQueryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var parts []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(parts, "\n")
}
