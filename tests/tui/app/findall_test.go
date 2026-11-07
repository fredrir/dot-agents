package app_test

// Global transcript search (/find) tests. The helpers use the findAll prefix
// to stay clear of the other feature tests that share package app_test.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func findAllStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := store.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func findAllSeedTeam(t *testing.T, db *store.Store, teamID, cwd, name string, now int64) string {
	t.Helper()
	agentID := "agent-" + teamID
	require.NoError(t, db.Tx(t.Context(), func(q *storedb.Queries) error {
		if err := q.UpsertTeam(t.Context(), storedb.UpsertTeamParams{ID: teamID, Cwd: cwd, Now: now}); err != nil {
			return err
		}
		if name != "" {
			if err := q.RenameTeam(t.Context(), storedb.RenameTeamParams{ID: teamID, Name: name}); err != nil {
				return err
			}
		}
		return q.InsertAgent(t.Context(), storedb.InsertAgentParams{
			ID: agentID, TeamID: teamID, Name: "", Path: "", Description: "root",
			Depth: 0, Mode: "root", Status: "idle", Cwd: cwd, Now: now,
		})
	}))
	return agentID
}

func findAllSeedChild(t *testing.T, db *store.Store, teamID, agentID, name, cwd string, now int64) {
	t.Helper()
	require.NoError(t, db.Q().InsertAgent(t.Context(), storedb.InsertAgentParams{
		ID: agentID, TeamID: teamID, Name: name, Path: name, Description: "helper",
		Depth: 1, Mode: "normal", Status: "idle", Cwd: cwd, Now: now,
	}))
}

func findAllBody(role string, parts ...map[string]any) string {
	if parts == nil {
		parts = []map[string]any{}
	}
	raw, err := json.Marshal(map[string]any{"role": role, "parts": parts})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func findAllText(text string) map[string]any {
	return map[string]any{"kind": "text", "text": text}
}

func findAllToolCall(name, arguments string) map[string]any {
	return map[string]any{"kind": "toolCall", "name": name, "arguments": arguments}
}

func findAllToolResult(name, text, summary string) map[string]any {
	return map[string]any{"kind": "toolResult", "name": name, "text": text, "summary": summary}
}

func findAllAppend(t *testing.T, db *store.Store, session, team, agent string, seq, now int64, role string, parts ...map[string]any) {
	t.Helper()
	require.NoError(t, db.Q().AppendTranscript(t.Context(), storedb.AppendTranscriptParams{
		SessionID: session, Seq: seq, TeamID: team, AgentID: agent,
		Role: role, Body: findAllBody(role, parts...), Now: now,
	}))
}

// findAllFixture seeds two projects, three roots and one child agent.
func findAllFixture(t *testing.T) (*store.Store, *app.Model) {
	t.Helper()
	db, _ := findAllStore(t)
	a1 := findAllSeedTeam(t, db, "team-a", "/work/alpha", "Alpha chat", 1000)
	a2 := findAllSeedTeam(t, db, "team-b", "/work/beta", "Beta chat", 2000)
	a3 := findAllSeedTeam(t, db, "team-c", "/work/alpha", "Alpha other", 3000)
	findAllSeedChild(t, db, "team-a", "agent-helper", "helper", "/work/alpha", 1100)

	findAllAppend(t, db, "team-a", "team-a", a1, 1, 1100, "user", findAllText("alpha needle-user"))
	findAllAppend(t, db, "team-a", "team-a", a1, 2, 1200, "assistant", findAllToolCall("bash", `{"command":"rg needle-toolcall"}`))
	findAllAppend(t, db, "team-a", "team-a", a1, 3, 1300, "tool", findAllToolResult("read", "needle-toolresult", ""))
	findAllAppend(t, db, "team-a", "team-a", a1, 4, 1400, "assistant", findAllText("needle-assistant"))
	findAllAppend(t, db, "session-helper", "team-a", "agent-helper", 1, 1500, "assistant", findAllText("needle-helper"))
	findAllAppend(t, db, "team-b", "team-b", a2, 1, 2100, "user", findAllText("needle-beta"))
	findAllAppend(t, db, "team-c", "team-c", a3, 1, 3100, "user", findAllText("needle-other"))

	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/alpha", Team: "team-a"})
	b2Size(t, model, 120, 36)
	return db, model
}

func findAllOpen(t *testing.T, model *app.Model) {
	t.Helper()
	model.SetComposer("/find")
	_, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Nil(t, cmd)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Find", model.Snapshot().ModalTitle)
}

func findAllType(t *testing.T, model *app.Model, text string) tea.Cmd {
	t.Helper()
	var cmd tea.Cmd
	for _, r := range text {
		code := r
		if r == ' ' {
			code = tea.KeySpace
		}
		_, cmd = model.Update(tea.KeyPressMsg{Code: code, Text: string(r)})
	}
	return cmd
}

// findAllDrain runs commands until they stop returning work. It must only be
// used with find commands: session-opening commands are asserted, never run.
func findAllDrain(t *testing.T, model *app.Model, cmd tea.Cmd) {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, inner := range batch {
				findAllDrain(t, model, inner)
			}
			return
		}
		_, next := model.Update(msg)
		cmd = next
	}
}

func findAllQuery(t *testing.T, model *app.Model, query string) {
	t.Helper()
	findAllOpen(t, model)
	findAllDrain(t, model, findAllType(t, model, query))
}

func TestFindAllSearchShowsHitsFiltersAndSnippets(t *testing.T) {
	_, model := findAllFixture(t)
	findAllQuery(t, model, "needle")

	view := b2PlainView(model)
	require.Contains(t, view, "7 hits")
	require.Contains(t, view, "page 1/1")
	require.Contains(t, view, "alpha")
	require.Contains(t, view, "Alpha chat")
	require.Contains(t, view, "Beta chat")
	require.Contains(t, view, "root")
	require.Contains(t, view, "assistant")
	require.Contains(t, view, "tool")
	require.Contains(t, view, "needle-user")
	require.Contains(t, view, "needle-toolcall")
	require.Contains(t, view, "needle-toolresult")
	require.Contains(t, view, "#1")

	raw := model.View().Content
	require.NotContains(t, raw, store.SnippetOpen, "highlight markers must never reach the terminal")
	require.NotContains(t, raw, store.SnippetClose, "highlight markers must never reach the terminal")
	require.Contains(t, xansi.Strip(raw), "needle-user")

	// Project filter: the current project has six of the seven hits.
	b2Send(t, model, "tab")
	findAllDrain(t, model, b2Send(t, model, "right"))
	view = b2PlainView(model)
	require.Contains(t, view, "project: alpha")
	require.Contains(t, view, "6 hits")
	require.Contains(t, view, "Alpha other")
	require.NotContains(t, view, "Beta chat")
	require.NotContains(t, view, "needle-beta")
}

func TestFindAllRoleSessionAgentAndGroupedViews(t *testing.T) {
	_, model := findAllFixture(t)
	findAllQuery(t, model, "needle")

	// Role: three user messages.
	for range 3 {
		b2Send(t, model, "tab")
	}
	findAllDrain(t, model, b2Send(t, model, "right"))
	view := b2PlainView(model)
	require.Contains(t, view, "role: user")
	require.Contains(t, view, "3 hits")
	require.Contains(t, view, "needle-user")
	require.Contains(t, view, "needle-beta")
	require.NotContains(t, view, "needle-toolcall")
	require.NotContains(t, view, "needle-toolresult")
	require.NotContains(t, view, "needle-assistant")

	// Back to all roles, then current session (team-a root only): four hits.
	findAllDrain(t, model, b2Send(t, model, "left"))
	b2Send(t, model, "tab")
	findAllDrain(t, model, b2Send(t, model, "right"))
	view = b2PlainView(model)
	require.Contains(t, view, "session: current")
	require.Contains(t, view, "4 hits")
	require.Contains(t, view, "needle-user")
	require.NotContains(t, view, "needle-helper", "child agent sessions are not the current root session")
	require.NotContains(t, view, "needle-beta")

	// Grouped conversations ignore role/session filters and show per-team metadata.
	findAllDrain(t, model, findAllCtrl(t, model, 'g'))
	view = b2PlainView(model)
	require.Contains(t, view, "conversations")
	require.Contains(t, view, "Alpha chat")
	require.Contains(t, view, "Beta chat")
	require.Contains(t, view, "Alpha other")
	require.Contains(t, view, "5 hits")
	require.Contains(t, view, "jump ")
	require.NotContains(t, view, "session: current", "grouped view has no session filter")

	// Switch back to message hits.
	findAllDrain(t, model, findAllCtrl(t, model, 'g'))
	view = b2PlainView(model)
	require.Contains(t, view, "hits")
	require.Contains(t, view, "needle-user")
}

func TestFindAllAgentFilterDiscoversHelpers(t *testing.T) {
	_, model := findAllFixture(t)
	findAllQuery(t, model, "needle")

	b2Send(t, model, "tab")
	b2Send(t, model, "tab")
	// Options are learned from the first page: all, helper, root variants.
	findAllDrain(t, model, b2Send(t, model, "right"))
	view := b2PlainView(model)
	require.Contains(t, view, "agent: helper")
	require.Contains(t, view, "1 hit")
	require.Contains(t, view, "needle-helper")
	require.NotContains(t, view, "needle-user")
	require.NotContains(t, view, "needle-beta")
}

func TestFindAllPaginationAndHomeEnd(t *testing.T) {
	db, _ := findAllStore(t)
	agent := findAllSeedTeam(t, db, "team-pages", "/work/pages", "Pages", 100)
	for seq := int64(1); seq <= 60; seq++ {
		findAllAppend(t, db, "team-pages", "team-pages", agent, seq, 100+seq, "user",
			findAllText(fmt.Sprintf("pagehit %02d", seq)))
	}
	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/pages", Team: "team-pages"})
	b2Size(t, model, 120, 36)
	findAllQuery(t, model, "pagehit")

	view := b2PlainView(model)
	require.Contains(t, view, "60 hits")
	require.Contains(t, view, "page 1/2")
	require.Contains(t, view, "#1")

	findAllDrain(t, model, b2Send(t, model, "]"))
	view = b2PlainView(model)
	require.Contains(t, view, "page 2/2")
	require.Contains(t, view, "#51")

	findAllDrain(t, model, b2Send(t, model, "["))
	require.Contains(t, b2PlainView(model), "page 1/2")

	findAllDrain(t, model, b2Send(t, model, "pgdown"))
	require.Contains(t, b2PlainView(model), "page 2/2")

	findAllDrain(t, model, b2Send(t, model, "home"))
	require.Contains(t, b2PlainView(model), "page 1/2")

	findAllDrain(t, model, b2Send(t, model, "end"))
	require.Contains(t, b2PlainView(model), "page 2/2")
}

func TestFindAllTruncationNote(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds the ranking window")
	}
	db, path := findAllStore(t)
	agent := findAllSeedTeam(t, db, "team-bulk", "/work/bulk", "Bulk", 100)
	findAllAppend(t, db, "team-bulk", "team-bulk", agent, 1, 100, "user", findAllText("bulkneedle opener"))

	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)")
	require.NoError(t, err)
	_, err = raw.ExecContext(t.Context(), `
		WITH RECURSIVE cnt(x) AS (
			SELECT 2
			UNION ALL
			SELECT x+1 FROM cnt WHERE x < ?
		)
		INSERT INTO transcripts (session_id, seq, team_id, agent_id, role, origin, body, created_at)
		SELECT 'team-bulk', x, 'team-bulk', ?, 'user', '', printf('bulkneedle %d', x), 100+x
		FROM cnt`, store.MaxRankedMatches+1, agent)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/bulk", Team: "team-bulk"})
	b2Size(t, model, 120, 36)
	findAllQuery(t, model, "bulkneedle")
	view := b2PlainView(model)
	require.Contains(t, view, fmt.Sprintf("%d hits", store.MaxRankedMatches+1))
	require.Contains(t, view, "recent 10k")
	require.Contains(t, view, "page 1/201")
}

func TestFindAllFocusCaptureEscAndCursor(t *testing.T) {
	_, model := findAllFixture(t)
	findAllOpen(t, model)
	require.NotNil(t, model.View().Cursor, "the query caret is visible")
	require.True(t, cursorInFindAllModal(model), "the caret sits inside the find content")

	model.SetComposer("draft")
	findAllDrain(t, model, findAllType(t, model, "needle"))
	require.Equal(t, "draft", model.Composer(), "typing in find never reaches the composer")
	require.Contains(t, b2PlainView(model), "needle")

	b2Send(t, model, "esc")
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "draft", model.Composer(), "esc restores the composer draft")

	// Focus returns to the composer.
	b2Type(t, model, "x")
	require.Equal(t, "draftx", model.Composer())
}

func findAllCtrl(t *testing.T, model *app.Model, code rune) tea.Cmd {
	t.Helper()
	_, cmd := model.Update(tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl})
	return cmd
}

func cursorInFindAllModal(model *app.Model) bool {
	view := model.View()
	if view.Cursor == nil {
		return false
	}
	content := model.Snapshot().ModalContent
	if content.Empty() {
		return false
	}
	x, y := view.Cursor.X, view.Cursor.Y
	return x >= content.Min.X && x < content.Max.X && y >= content.Min.Y && y < content.Max.Y
}

func TestFindAllEmptyErrorAndStaleResults(t *testing.T) {
	_, model := findAllFixture(t)
	findAllOpen(t, model)
	require.Contains(t, b2PlainView(model), "type to search all transcripts")

	findAllDrain(t, model, findAllType(t, model, "-needle"))
	require.Contains(t, b2PlainView(model), "add a term to search")

	b2Send(t, model, "ctrl+u")
	// Fetch a results message for "needle" but delay delivering it.
	_, _ = model.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	_, tick := model.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	require.NotNil(t, tick)
	debounce := tick()
	_, searchCmd := model.Update(debounce)
	require.NotNil(t, searchCmd)
	stale := searchCmd()
	require.NotNil(t, stale)

	// Change the query before the old result arrives.
	b2Send(t, model, "ctrl+u")
	findAllDrain(t, model, findAllType(t, model, "zzz"))
	_, _ = model.Update(stale)
	view := b2PlainView(model)
	require.NotContains(t, view, "needle-user", "stale results are discarded")
	require.Contains(t, view, "no matches")

	// A closed store surfaces an error, not a panic or a blocking update.
	errDB, errModel := findAllFixture(t)
	findAllOpen(t, errModel)
	require.NoError(t, errDB.Close())
	findAllDrain(t, errModel, findAllType(t, errModel, "needle"))
	view = b2PlainView(errModel)
	require.Contains(t, view, "search failed")
	require.Contains(t, view, "ctrl+r retry")
	require.NotNil(t, findAllCtrl(t, errModel, 'r'), "ctrl+r schedules a retry command")
}

func TestFindAllEnterCurrentSessionSeedsTranscriptSearch(t *testing.T) {
	_, model := findAllFixture(t)
	findAllQuery(t, model, "needle-user")
	findAllDrain(t, model, b2Send(t, model, "enter"))
	require.Equal(t, 0, model.ModalDepth(), "enter closes find")

	// Current root session: the hit text is populated into transcript search.
	b2Send(t, model, "ctrl+f")
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "search", model.Snapshot().ModalTitle)
	require.Contains(t, b2PlainView(model), "needle-user")
}

func TestFindAllEnterOtherConversationOpensIt(t *testing.T) {
	_, model := findAllFixture(t)
	findAllQuery(t, model, "needle-beta")
	cmd := b2Send(t, model, "enter")
	require.NotNil(t, cmd, "the open command is started for the hit conversation")
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "team-b", model.WelcomeStatus().Session,
		"the open command was started for the hit's conversation")
}

func TestFindAllNarrowAndShortView(t *testing.T) {
	_, model := findAllFixture(t)
	findAllQuery(t, model, "needle")
	for _, size := range []struct{ width, height int }{{40, 10}, {24, 6}} {
		b2Size(t, model, size.width, size.height)
		view := b2PlainView(model)
		b2LineWidths(t, view, size.width)
		require.NotEmpty(t, view)
	}
}

func TestFindAllSearchAllAlias(t *testing.T) {
	_, model := findAllFixture(t)
	model.SetComposer("/search-all")
	_, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Nil(t, cmd)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Find", model.Snapshot().ModalTitle)
}

func TestFindAllSearchIsDeferredToCommand(t *testing.T) {
	_, model := findAllFixture(t)
	findAllOpen(t, model)
	start := time.Now()
	for _, r := range strings.Repeat("a", 40) {
		_, _ = model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	require.Less(t, time.Since(start), time.Second, "Update only schedules the search")
	require.Contains(t, b2PlainView(model), "searching…")
}
