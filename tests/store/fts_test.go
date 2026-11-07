package store_test

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func searchBody(role string, parts ...map[string]any) string {
	if parts == nil {
		parts = []map[string]any{}
	}
	raw, err := json.Marshal(map[string]any{"role": role, "parts": parts})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func textPart(text string) map[string]any {
	return map[string]any{"kind": "text", "text": text}
}

func thinkingPart(text string) map[string]any {
	return map[string]any{"kind": "thinking", "text": text}
}

func toolCallPart(name, arguments string) map[string]any {
	return map[string]any{"kind": "toolCall", "name": name, "arguments": arguments}
}

func toolResultPart(name, text, summary string) map[string]any {
	return map[string]any{"kind": "toolResult", "name": name, "text": text, "summary": summary}
}

func imagePart(dataURL string) map[string]any {
	return map[string]any{"kind": "image", "text": dataURL, "mimeType": "image/png"}
}

func searchTeam(t *testing.T, db *store.Store, teamID, cwd string, now int64) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: teamID, Cwd: cwd, Now: now}); err != nil {
			return err
		}
		return q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: teamID + "-agent", TeamID: teamID, Description: "root", Mode: "root", Status: "idle", Cwd: cwd, Now: now,
		})
	}))
}

func appendSearchMessage(t *testing.T, db *store.Store, session, team, agent string, seq, now int64, role, origin string, parts ...map[string]any) {
	t.Helper()
	require.NoError(t, db.Q().AppendTranscript(context.Background(), storedb.AppendTranscriptParams{
		SessionID: session, Seq: seq, TeamID: team, AgentID: agent,
		Role: role, Origin: origin, Body: searchBody(role, parts...), Now: now,
	}))
}

func searchHits(t *testing.T, db *store.Store, query store.SearchQuery) []store.SearchHit {
	t.Helper()
	hits, _, err := db.SearchTranscripts(context.Background(), query)
	require.NoError(t, err)
	return hits
}

func hitBodies(hits []store.SearchHit) []string {
	bodies := make([]string, 0, len(hits))
	for _, hit := range hits {
		bodies = append(bodies, fmt.Sprintf("%s/%d", hit.SessionID, hit.Seq))
	}
	return bodies
}

func TestSearchMigrationBackfillAndDown(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	raw, provider := openMigrationDB(t, path)

	_, err := provider.UpTo(ctx, 4)
	require.NoError(t, err)
	_, err = raw.ExecContext(ctx, `INSERT INTO teams (id, cwd, created_at, updated_at) VALUES ('team-a', '/work/alpha', 10, 10)`)
	require.NoError(t, err)
	_, err = raw.ExecContext(ctx, `INSERT INTO agents (id, team_id, name, path, description, depth, mode, status, cwd, created_at, updated_at)
		VALUES ('agent-a', 'team-a', 'root', '', 'root', 0, 'root', 'idle', '/work/alpha', 10, 10)`)
	require.NoError(t, err)
	bodies := []string{
		searchBody("user", textPart("backfill needle in prose")),
		searchBody("assistant", toolCallPart("bash", `{"command":"rg toolcall-needle"}`)),
		searchBody("tool", toolResultPart("read", "--- a/x\n+++ b/x\n+diff-needle", "one diff")),
		searchBody("assistant", thinkingPart("private-thought must stay unindexed")),
		`not json backfill-raw-needle`,
	}
	for seq, body := range bodies {
		_, err = raw.ExecContext(ctx, `INSERT INTO transcripts (session_id, seq, team_id, agent_id, role, origin, body, created_at)
			VALUES ('team-a', ?, 'team-a', 'agent-a', 'user', '', ?, ?)`, seq+1, body, 100+seq)
		require.NoError(t, err)
	}
	_, err = provider.Up(ctx)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	db, err := store.Open(ctx, path)
	require.NoError(t, err)
	for term, want := range map[string]int{
		"prose":           1,
		"toolcall-needle": 1,
		"diff-needle":     1,
		"backfill-raw":    1,
		"private-thought": 0,
	} {
		hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: term})
		require.NoError(t, err, term)
		require.Equal(t, want, total, term)
		require.Len(t, hits, want, term)
	}
	hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "prose"})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Contains(t, hits[0].Snippet, store.SnippetOpen+"prose"+store.SnippetClose)
	byCwd, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "prose", Cwd: "/work/alpha"})
	require.NoError(t, err)
	require.Equal(t, 1, total, "cwd_key backfill")
	require.Len(t, byCwd, 1)
	_, total, err = db.SearchTranscripts(ctx, store.SearchQuery{Text: "prose", Cwd: "/work/beta"})
	require.NoError(t, err)
	require.Zero(t, total, "cwd filter must stay exact")
	require.NoError(t, db.Close())

	// Down with existing rows must remove only the index, then Up must
	// rebuild it from the surviving transcripts.
	raw, provider = openMigrationDB(t, path)
	_, err = provider.DownTo(ctx, 4)
	require.NoError(t, err)
	var objects int
	require.NoError(t, raw.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('transcript_fts', 'transcript_fts_insert', 'transcript_fts_delete', 'teams_fts_cwd', 'transcript_fts_new', 'transcript_fts_old')`).Scan(&objects))
	require.Zero(t, objects)
	var transcripts int
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM transcripts`).Scan(&transcripts))
	require.Equal(t, len(bodies), transcripts)
	_, err = provider.Up(ctx)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	db, err = store.Open(ctx, path)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	hits, total, err = db.SearchTranscripts(ctx, store.SearchQuery{Text: "diff-needle"})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, hits, 1)
	_, total, err = db.SearchTranscripts(ctx, store.SearchQuery{Text: "diff-needle", Cwd: "/work/alpha"})
	require.NoError(t, err)
	require.Equal(t, 1, total, "rebuilt cwd_key")
}

func TestSearchCwdFilterIsExact(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	// These paths tokenize to overlapping words in FTS5 but must not overlap
	// as filters: cwd_key hashes the whole path into one exact token.
	cwds := []string{"/work/a-b", "/work/a/b", "/work/a b", "/work/ab", "/work/a"}
	for i, cwd := range cwds {
		team := fmt.Sprintf("team-%d", i)
		searchTeam(t, db, team, cwd, int64(i+1))
		appendSearchMessage(t, db, team, team, team+"-agent", 1, int64(i+1), "user", "",
			textPart("shared needle in "+cwd))
	}
	for i, cwd := range cwds {
		hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Cwd: cwd})
		require.NoError(t, err, cwd)
		require.Equal(t, 1, total, cwd)
		require.Len(t, hits, 1, cwd)
		require.Equal(t, fmt.Sprintf("team-%d", i), hits[0].TeamID, cwd)
	}
	_, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Cwd: "/work/absent"})
	require.NoError(t, err)
	require.Zero(t, total)
}

func TestSearchDoesNotSearchCwdKey(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	appendSearchMessage(t, db, "team-a", "team-a", "team-a-agent", 1, 1, "user", "", textPart("ordinary prose"))

	// cwd_key is an indexed column for filtering, but user terms stay scoped to
	// body. Otherwise a hex prefix would match every project with that path.
	hexKey := cwdKeyForTest("/work/alpha")
	for _, text := range []string{"2f*", hexKey, hexKey + "*"} {
		_, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: text})
		require.NoError(t, err, text)
		require.Zero(t, total, "cwd_key leaked into text search: %s", text)
	}
	_, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "ordinary", Cwd: "/work/alpha"})
	require.NoError(t, err)
	require.Equal(t, 1, total)
}

func TestSearchCwdFollowsTeamMove(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	appendSearchMessage(t, db, "team-a", "team-a", "team-a-agent", 1, 1, "user", "", textPart("movable needle"))

	require.Equal(t, 1, mustSearchTotal(t, db, store.SearchQuery{Text: "needle", Cwd: "/work/alpha"}))
	require.NoError(t, db.Q().SetTeamCwd(ctx, storedb.SetTeamCwdParams{ID: "team-a", Cwd: "/work/beta", Now: 2}))
	require.Zero(t, mustSearchTotal(t, db, store.SearchQuery{Text: "needle", Cwd: "/work/alpha"}), "old cwd after move")
	require.Equal(t, 1, mustSearchTotal(t, db, store.SearchQuery{Text: "needle", Cwd: "/work/beta"}), "new cwd after move")
	require.Equal(t, 1, mustSearchTotal(t, db, store.SearchQuery{Text: "needle"}), "unfiltered search after move")

	// UpsertTeam only refreshes activity; it must not move the conversation or
	// fire the cwd rewrite.
	require.NoError(t, db.Q().UpsertTeam(ctx, storedb.UpsertTeamParams{ID: "team-a", Cwd: "/work/gamma", Now: 3}))
	require.Equal(t, 1, mustSearchTotal(t, db, store.SearchQuery{Text: "needle", Cwd: "/work/beta"}), "UpsertTeam must not move cwd")
}

func mustSearchTotal(t *testing.T, db *store.Store, query store.SearchQuery) int {
	t.Helper()
	_, total, err := db.SearchTranscripts(context.Background(), query)
	require.NoError(t, err)
	return total
}

// TestSearchQueryPlans pins the two-phase search shape: one MATCH scan for
// the count and one for ranking/grouping, no post-match join back into FTS for
// the page, and no second match scan in the grouped sessions query.
func TestSearchQueryPlans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := store.Open(context.Background(), path)
	require.NoError(t, err)
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	appendSearchMessage(t, db, "team-a", "team-a", "team-a-agent", 1, 1, "user", "", textPart("plan needle"))
	require.NoError(t, db.Close())

	raw, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	require.NoError(t, err)
	defer func() { _ = raw.Close() }()

	match := `"needle" cwd_key : ` + cwdKeyForTest("/work/alpha")
	cases := []struct {
		name      string
		query     string
		args      []any
		want      []string
		avoid     []string
		wantScans int
	}{
		{
			name:      "count",
			query:     `SELECT CAST(COUNT(*) AS INTEGER) FROM transcript_fts WHERE transcript_fts MATCH ?`,
			args:      []any{match},
			want:      []string{"SCAN transcript_fts VIRTUAL TABLE"},
			avoid:     []string{"teams"},
			wantScans: 1,
		},
		{
			name: "rank",
			query: `WITH recent AS MATERIALIZED (
				SELECT transcript_fts.rowid AS rowid, bm25(transcript_fts) AS score,
					CAST(transcript_fts.created_at AS INTEGER) AS created_at,
					transcript_fts.session_id AS session_id,
					CAST(transcript_fts.seq AS INTEGER) AS seq
				FROM transcript_fts WHERE transcript_fts MATCH ?
				ORDER BY transcript_fts.rowid DESC LIMIT ?
			) SELECT rowid, score FROM recent
			ORDER BY score, created_at DESC, session_id, seq LIMIT ? OFFSET ?`,
			args:      []any{match, store.MaxRankedMatches, 50, 0},
			want:      []string{"MATERIALIZE recent", "SCAN recent", "TEMP B-TREE FOR ORDER BY"},
			avoid:     []string{"teams"},
			wantScans: 1,
		},
		{
			name: "page",
			query: `SELECT transcript_fts.rowid, ` + snippetSQLForTest() + ` FROM transcript_fts
				WHERE transcript_fts MATCH ?
					AND transcript_fts.rowid IN (SELECT value FROM json_each(?))`,
			args:      []any{match, `[1]`},
			want:      []string{"json_each"},
			wantScans: 1,
		},
		{
			name: "sessions",
			query: `WITH recent AS MATERIALIZED (
				SELECT transcript_fts.rowid AS rowid, transcript_fts.team_id AS team_id,
					transcript_fts.session_id AS session_id,
					CAST(transcript_fts.seq AS INTEGER) AS seq, bm25(transcript_fts) AS score
				FROM transcript_fts WHERE transcript_fts MATCH ?
				ORDER BY transcript_fts.rowid DESC LIMIT ?
			), grouped AS (
				SELECT team_id, CAST(COUNT(*) AS INTEGER) AS hits, MIN(score) AS score, rowid, session_id, seq
				FROM recent GROUP BY team_id
			) SELECT g.team_id, t.cwd, t.name, CAST(t.updated_at AS INTEGER), g.hits,
				g.session_id, g.seq, g.rowid, g.score
			FROM grouped AS g JOIN teams AS t ON t.id = g.team_id
			ORDER BY g.score, t.updated_at DESC, g.team_id LIMIT ?`,
			args:      []any{match, store.MaxRankedMatches, 20},
			want:      []string{"MATERIALIZE recent", "USE TEMP B-TREE FOR GROUP BY"},
			wantScans: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := perfQueryPlan(t, raw, tc.query, tc.args...)
			t.Log(plan)
			for _, want := range tc.want {
				require.Contains(t, plan, want)
			}
			for _, avoid := range tc.avoid {
				require.NotContains(t, plan, avoid)
			}
			if scans := strings.Count(plan, "SCAN transcript_fts VIRTUAL TABLE"); scans != tc.wantScans {
				t.Fatalf("fts scans = %d, want %d:\n%s", scans, tc.wantScans, plan)
			}
		})
	}
}

func cwdKeyForTest(cwd string) string {
	return hex.EncodeToString([]byte(cwd))
}

func snippetSQLForTest() string {
	return "snippet(transcript_fts, 7, char(2), char(3), '…', 12)"
}

func openMigrationDB(t *testing.T, path string) (*sql.DB, *goose.Provider) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, os.DirFS("../../internal/store/migrations"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db, provider
}

func TestSearchTriggersTrackInsertDeleteAndRewind(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	agent := "team-a-agent"
	appendSearchMessage(t, db, "team-a", "team-a", agent, 1, 100, "user", "", textPart("first alpha"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 2, 200, "assistant", "", textPart("second beta"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 3, 300, "user", "", textPart("third gamma"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 4, 400, "assistant", "", textPart("fourth delta"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 5, 500, "tool", "", toolResultPart("read", "fifth epsilon", ""))

	require.Equal(t, []string{"team-a/1"}, hitBodies(searchHits(t, db, store.SearchQuery{Text: "alpha"})))
	require.Equal(t, []string{"team-a/5"}, hitBodies(searchHits(t, db, store.SearchQuery{Text: "epsilon"})))

	require.NoError(t, db.TruncateTranscript(ctx, "team-a", 2))
	for _, term := range []string{"gamma", "delta", "epsilon"} {
		hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: term})
		require.NoError(t, err)
		require.Zero(t, total, term)
		require.Empty(t, hits, term)
	}
	require.Equal(t, []string{"team-a/2"}, hitBodies(searchHits(t, db, store.SearchQuery{Text: "beta"})))

	// Rewind reuses freed seqs. The insert trigger must add the new text and
	// the old text must not linger.
	appendSearchMessage(t, db, "team-a", "team-a", agent, 3, 600, "user", "", textPart("third zeta"))
	require.Equal(t, []string{"team-a/3"}, hitBodies(searchHits(t, db, store.SearchQuery{Text: "zeta"})))
	require.Empty(t, searchHits(t, db, store.SearchQuery{Text: "gamma"}))

	require.NoError(t, db.TruncateTranscript(ctx, "team-a", 0))
	hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "zeta"})
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, hits)
}

func TestSearchQuerySyntax(t *testing.T) {
	db := open(t)
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	agent := "team-a-agent"
	appendSearchMessage(t, db, "team-a", "team-a", agent, 1, 1, "user", "", textPart("alpha beta gamma"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 2, 2, "assistant", "", textPart("alpha delta"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 3, 3, "user", "", textPart("alphabet soup"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 4, 4, "user", "", textPart("café résumé"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 5, 5, "tool", "", toolResultPart("read", "internal/store/search.go", ""))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 6, 6, "assistant", "", textPart(`the "quoted" phrase`))

	tests := []struct {
		name string
		text string
		seqs []string
	}{
		{name: "implicit and", text: "alpha beta", seqs: []string{"team-a/1"}},
		{name: "phrase", text: `"alpha beta"`, seqs: []string{"team-a/1"}},
		{name: "phrase excludes other word", text: `"alpha beta gamma"`, seqs: []string{"team-a/1"}},
		{name: "prefix", text: "alph*", seqs: []string{"team-a/1", "team-a/2", "team-a/3"}},
		{name: "phrase prefix", text: `"alpha be"*`, seqs: []string{"team-a/1"}},
		{name: "exclusion", text: "alpha -delta", seqs: []string{"team-a/1"}},
		{name: "quoted exclusion", text: `alpha -"delta"`, seqs: []string{"team-a/1"}},
		{name: "unicode diacritics", text: "cafe", seqs: []string{"team-a/4"}},
		{name: "unicode accent removed", text: "resume", seqs: []string{"team-a/4"}},
		{name: "path phrase", text: "internal/store/search.go", seqs: []string{"team-a/5"}},
		{name: "punctuation trimmed", text: "(alpha),", seqs: []string{"team-a/1", "team-a/2"}},
		{name: "quotes are literal content", text: `"quoted"`, seqs: []string{"team-a/6"}},
		{name: "unterminated quote is phrase", text: `"alpha beta`, seqs: []string{"team-a/1"}},
		{name: "fts column syntax is inert", text: `alpha:beta`, seqs: []string{"team-a/1"}},
		{name: "fts or syntax is inert", text: `alpha OR beta`, seqs: nil},
		{name: "injection stays literal", text: `alpha" OR "delta`, seqs: nil},
		{name: "no hits", text: "absent", seqs: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hits := searchHits(t, db, store.SearchQuery{Text: tc.text})
			require.ElementsMatch(t, tc.seqs, hitBodies(hits))
		})
	}

	for _, text := range []string{"", "   ", "---", "-", "!*"} {
		_, _, err := db.SearchTranscripts(context.Background(), store.SearchQuery{Text: text})
		require.ErrorIs(t, err, store.ErrSearchQueryEmpty, text)
	}
	_, _, err := db.SearchTranscripts(context.Background(), store.SearchQuery{Text: "-alpha"})
	require.ErrorIs(t, err, store.ErrSearchQueryEmpty)
	_, _, err = db.SearchTranscripts(context.Background(), store.SearchQuery{Text: "-alpha", Cwd: "/work/alpha"})
	require.ErrorIs(t, err, store.ErrSearchQueryEmpty, "cwd is a filter, not a search term")
	many := strings.TrimSpace(strings.Repeat("word ", 40))
	_, _, err = db.SearchTranscripts(context.Background(), store.SearchQuery{Text: many})
	require.ErrorIs(t, err, store.ErrSearchQueryTooComplex)
	_, _, err = db.SearchTranscripts(context.Background(), store.SearchQuery{Text: "alpha", Limit: -1})
	require.ErrorIs(t, err, store.ErrSearchQueryInvalid)
	_, _, err = db.SearchTranscripts(context.Background(), store.SearchQuery{Text: "alpha", Offset: -1})
	require.ErrorIs(t, err, store.ErrSearchQueryInvalid)
}

func TestSearchFiltersPaginationAndSessions(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	searchTeam(t, db, "team-a", "/work/alpha", 10)
	searchTeam(t, db, "team-b", "/work/beta", 20)
	require.NoError(t, db.Q().RenameTeam(ctx, storedb.RenameTeamParams{ID: "team-a", Name: "Alpha work"}))
	require.NoError(t, db.Q().RenameTeam(ctx, storedb.RenameTeamParams{ID: "team-b", Name: "Beta work"}))

	agentA, agentB := "team-a-agent", "team-b-agent"
	appendSearchMessage(t, db, "team-a", "team-a", agentA, 1, 1000, "user", "", textPart("needle one"))
	appendSearchMessage(t, db, "team-a", "team-a", agentA, 2, 2000, "assistant", "", textPart("needle two"))
	appendSearchMessage(t, db, "team-a", "team-a", agentA, 3, 3000, "tool", "", toolResultPart("read", "needle three", ""))
	require.NoError(t, db.Q().InsertAgent(ctx, storedb.InsertAgentParams{
		ID: "child-agent", TeamID: "team-a", Path: "child", Description: "child", Mode: "subagent", Status: "idle", Cwd: "/work/alpha", Now: 1,
	}))
	appendSearchMessage(t, db, "child-a", "team-a", "child-agent", 1, 4000, "user", "task", textPart("needle child"))
	appendSearchMessage(t, db, "team-b", "team-b", agentB, 1, 5000, "user", "", textPart("needle beta"))

	all := searchHits(t, db, store.SearchQuery{Text: "needle", Limit: 10})
	require.Len(t, all, 5)
	require.Equal(t, []int{1, 2, 3, 4, 5}, []int{all[0].Rank, all[1].Rank, all[2].Rank, all[3].Rank, all[4].Rank})

	page1, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Limit: 2, Offset: 0})
	require.NoError(t, err)
	require.Equal(t, 5, total)
	require.Len(t, page1, 2)
	require.Equal(t, 1, page1[0].Rank)
	require.Equal(t, 2, page1[1].Rank)
	page2, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Limit: 2, Offset: 2})
	require.NoError(t, err)
	require.Equal(t, 5, total)
	require.Len(t, page2, 2)
	require.Equal(t, 3, page2[0].Rank)
	require.Equal(t, 4, page2[1].Rank)
	page3, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Limit: 2, Offset: 4})
	require.NoError(t, err)
	require.Equal(t, 5, total)
	require.Len(t, page3, 1)
	require.Equal(t, 5, page3[0].Rank)
	beyond, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Limit: 2, Offset: 20})
	require.NoError(t, err)
	require.Equal(t, 5, total)
	require.Empty(t, beyond)

	byCwd, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Cwd: "/work/alpha"})
	require.NoError(t, err)
	require.Equal(t, 4, total)
	for _, hit := range byCwd {
		require.Equal(t, "team-a", hit.TeamID)
	}
	bySession, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Session: "child-a"})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "child-a", bySession[0].SessionID)
	byAgent, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Agent: agentB})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "team-b", byAgent[0].TeamID)
	byRole, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Role: "tool"})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "team-a", byRole[0].TeamID)
	byOrigin, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", Agent: "child-agent", Role: "user"})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "task", byOrigin[0].Origin)

	after, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needle", After: time.UnixMilli(4000)})
	require.NoError(t, err)
	require.Equal(t, 2, total, "After is inclusive")
	for _, hit := range after {
		require.GreaterOrEqual(t, hit.CreatedAt, int64(4000))
	}
	combined, total, err := db.SearchTranscripts(ctx, store.SearchQuery{
		Text: "needle", Cwd: "/work/alpha", Role: "assistant", After: time.UnixMilli(2000),
	})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "team-a/2", hitBodies(combined)[0])

	sessions, err := db.SearchSessions(ctx, "needle", 10)
	require.NoError(t, err)
	require.Len(t, sessions, 2)
	byTeam := map[string]store.ConversationHit{}
	for _, session := range sessions {
		byTeam[session.TeamID] = session
	}
	require.Equal(t, 4, byTeam["team-a"].Hits)
	require.Equal(t, "Alpha work", byTeam["team-a"].Name)
	require.Equal(t, "/work/alpha", byTeam["team-a"].Cwd)
	require.Contains(t, byTeam["team-a"].Snippet, store.SnippetOpen+"needle"+store.SnippetClose)
	require.NotEmpty(t, byTeam["team-a"].BestSessionID)
	require.Greater(t, byTeam["team-a"].BestSeq, int64(0))
	require.Equal(t, 1, byTeam["team-b"].Hits)
	require.Equal(t, "Beta work", byTeam["team-b"].Name)
	limited, err := db.SearchSessions(ctx, "needle", 1)
	require.NoError(t, err)
	require.Len(t, limited, 1)
	_, err = db.SearchSessions(ctx, " ", 10)
	require.ErrorIs(t, err, store.ErrSearchQueryEmpty)
	_, err = db.SearchSessions(ctx, "needle", -1)
	require.ErrorIs(t, err, store.ErrSearchQueryInvalid)
}

func TestSearchSnippetAndIndexedParts(t *testing.T) {
	db := open(t)
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	agent := "team-a-agent"
	long := strings.Repeat("filler ", 40) + "also-needle" + strings.Repeat(" tail", 40)
	appendSearchMessage(t, db, "team-a", "team-a", agent, 1, 1, "user", "", textPart(long))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 2, 2, "assistant", "",
		thinkingPart("secret-thought"), textPart("visible-text"), imagePart("data:image/png;base64,secret-image-data"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 3, 3, "tool", "",
		toolResultPart("apply_patch", "--- a/file\n+++ b/file\n+diff-needle\n", "patched file"))
	appendSearchMessage(t, db, "team-a", "team-a", agent, 4, 4, "assistant", "",
		toolCallPart("bash", `{"command":"echo call-needle"}`))

	hits := searchHits(t, db, store.SearchQuery{Text: "also-needle"})
	require.Len(t, hits, 1)
	require.Contains(t, hits[0].Snippet, store.SnippetOpen+"also-needle"+store.SnippetClose)
	require.Contains(t, hits[0].Snippet, store.SnippetEllipsis)
	require.NotContains(t, hits[0].Snippet, `"parts"`)
	require.NotContains(t, hits[0].Snippet, `"role"`)
	plain := store.PlainSnippet(hits[0].Snippet)
	require.Contains(t, strings.Fields(plain), "also-needle")
	require.NotContains(t, plain, store.SnippetOpen)
	require.NotContains(t, plain, store.SnippetClose)

	for term, want := range map[string]int{"visible-text": 1, "secret-thought": 0, "secret-image-data": 0, "diff-needle": 1, "call-needle": 1, "patched file": 1} {
		_, total, err := db.SearchTranscripts(context.Background(), store.SearchQuery{Text: term})
		require.NoError(t, err, term)
		require.Equal(t, want, total, term)
	}
	hits = searchHits(t, db, store.SearchQuery{Text: "diff-needle"})
	require.Contains(t, hits[0].Snippet, "+"+store.SnippetOpen+"diff-needle"+store.SnippetClose)
}

func TestSearchSessionsEmptyWhenNoMatches(t *testing.T) {
	db := open(t)
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	appendSearchMessage(t, db, "team-a", "team-a", "team-a-agent", 1, 1, "user", "", textPart("present"))
	hits, err := db.SearchSessions(context.Background(), "absent", 10)
	require.NoError(t, err)
	require.Empty(t, hits)
}

func TestSearchTruncatedWindow(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	searchTeam(t, db, "team-a", "/work/alpha", 1)
	body := searchBody("user", textPart("streamed row"))
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		for seq := int64(1); seq <= store.MaxRankedMatches+1; seq++ {
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: "team-a", Seq: seq, TeamID: "team-a", AgentID: "team-a-agent",
				Role: "user", Body: body, Now: seq,
			}); err != nil {
				return err
			}
		}
		return nil
	}))

	hits, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "streamed", Limit: 50})
	require.NoError(t, err)
	require.Equal(t, store.MaxRankedMatches+1, total)
	require.Len(t, hits, 50)
	require.True(t, hits[0].Truncated)

	last, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "streamed", Limit: 1, Offset: store.MaxRankedMatches - 1})
	require.NoError(t, err)
	require.Equal(t, store.MaxRankedMatches+1, total)
	require.Len(t, last, 1)
	require.Equal(t, store.MaxRankedMatches, last[0].Rank)
	require.True(t, last[0].Truncated)

	beyond, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "streamed", Limit: 1, Offset: store.MaxRankedMatches})
	require.NoError(t, err)
	require.Equal(t, store.MaxRankedMatches+1, total)
	require.Empty(t, beyond)

	sessions, err := db.SearchSessions(ctx, "streamed", 10)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Equal(t, store.MaxRankedMatches, sessions[0].Hits)
	require.True(t, sessions[0].Truncated)
}
