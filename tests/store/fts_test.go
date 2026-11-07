package store_test

import (
	"context"
	"database/sql"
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
	require.NoError(t, db.Close())

	// Down with existing rows must remove only the index, then Up must
	// rebuild it from the surviving transcripts.
	raw, provider = openMigrationDB(t, path)
	_, err = provider.DownTo(ctx, 4)
	require.NoError(t, err)
	var objects int
	require.NoError(t, raw.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('transcript_fts', 'transcript_fts_insert', 'transcript_fts_delete')`).Scan(&objects))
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
