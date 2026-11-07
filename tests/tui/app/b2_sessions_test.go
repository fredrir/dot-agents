package app_test

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func b2OpenStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func b2UserBody(text string) string {
	return `{"role":"user","parts":[{"kind":"text","text":"` + text + `"}]}`
}

func b2SeedConversation(t *testing.T, db *store.Store, id, cwd, name, text string, updated int64) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: id, Cwd: cwd, Now: updated}); err != nil {
			return err
		}
		if name != "" {
			if err := q.RenameTeam(ctx, storedb.RenameTeamParams{ID: id, Name: name}); err != nil {
				return err
			}
		}
		agentID := "a-" + id
		if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: agentID, TeamID: id, Name: "lead", Path: "", Description: "root",
			Depth: 0, Mode: "root", Status: "idle", Cwd: cwd, Now: updated,
		}); err != nil {
			return err
		}
		return q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
			SessionID: id, Seq: 1, TeamID: id, AgentID: agentID,
			Role: "user", Origin: "", Body: b2UserBody(text), Now: updated,
		})
	}))
}

func b2SeedMany(t *testing.T, db *store.Store, count int) {
	t.Helper()
	for i := 1; i <= count; i++ {
		id := fmt.Sprintf("c%02d", i)
		b2SeedConversation(t, db, id, "/work/alpha",
			fmt.Sprintf("Conversation %02d", i), fmt.Sprintf("opening %02d", i), int64(1000+i))
	}
}

func b2OpenSessions(t *testing.T, model *app.Model) {
	t.Helper()
	cmd := b2Send(t, model, "alt+s")
	require.NotNil(t, cmd)
	b2RunPrefs(t, model, cmd)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Sessions", model.Snapshot().ModalTitle)
}

func TestB2SessionBrowserLoadsSearchesAndPages(t *testing.T) {
	db := b2OpenStore(t)
	b2SeedMany(t, db, 22)
	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/alpha"})
	b2Size(t, model, 110, 30)
	b2OpenSessions(t, model)

	view := b2PlainView(model)
	require.Contains(t, view, "Conversation 22")
	require.Contains(t, view, "page 1/2")
	require.Contains(t, view, "20 of 22 conversations")

	// Search runs through the store query and replaces the page.
	b2Send(t, model, "/")
	b2Type(t, model, "19")
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	view = b2PlainView(model)
	require.Contains(t, view, "Conversation 19")
	require.NotContains(t, view, "Conversation 22")
	require.Contains(t, view, "page 1/1")

	// Clearing the search restores both pages.
	b2Send(t, model, "/")
	b2Send(t, model, "ctrl+u")
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	b2RunPrefs(t, model, b2Send(t, model, "]"))
	view = b2PlainView(model)
	require.Contains(t, view, "page 2/2")
	require.Contains(t, view, "Conversation 02")
	require.Contains(t, view, "Conversation 01")
	require.NotContains(t, view, "Conversation 22")

	b2Send(t, model, "esc")
	require.Equal(t, 0, model.ModalDepth())
}

func TestB2SessionBrowserProjectFilter(t *testing.T) {
	db := b2OpenStore(t)
	b2SeedConversation(t, db, "c1", "/work/alpha", "Alpha one", "first", 100)
	b2SeedConversation(t, db, "c2", "/work/beta", "Beta notes", "second", 200)
	b2SeedConversation(t, db, "c3", "/work/alpha", "Alpha two", "third", 300)
	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/beta"})
	b2Size(t, model, 110, 30)
	b2OpenSessions(t, model)

	b2RunPrefs(t, model, b2Send(t, model, "right"))
	view := b2PlainView(model)
	require.Contains(t, view, "Project: alpha (2)")
	require.Contains(t, view, "Alpha two")
	require.Contains(t, view, "Alpha one")
	require.NotContains(t, view, "Beta notes")

	b2RunPrefs(t, model, b2Send(t, model, "right"))
	view = b2PlainView(model)
	require.Contains(t, view, "Project: beta (1)")
	require.Contains(t, view, "Beta notes")
	require.NotContains(t, view, "Alpha one")
}

func TestB2SessionRenamePersistsAndReloads(t *testing.T) {
	db := b2OpenStore(t)
	b2SeedConversation(t, db, "c1", "/work/alpha", "Old name", "first", 100)
	b2SeedConversation(t, db, "c2", "/work/alpha", "Conversation 02", "second", 200)
	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/alpha"})
	b2Size(t, model, 110, 30)
	b2OpenSessions(t, model)

	b2Send(t, model, "r")
	b2Send(t, model, "ctrl+u")
	b2Type(t, model, "Renamed chat")
	rename := b2Send(t, model, "enter")
	require.NotNil(t, rename)
	renameMsg := rename()
	_, reload := model.Update(renameMsg)
	b2RunPrefs(t, model, reload)

	team, err := db.Q().GetTeam(t.Context(), "c2")
	require.NoError(t, err)
	require.Equal(t, "Renamed chat", team.Name)
	require.Equal(t, int64(200), team.UpdatedAt, "renaming does not reorder conversations")
	view := b2PlainView(model)
	require.Contains(t, view, "Renamed chat")
	require.Contains(t, view, "Old name")
}

func TestB2SessionOpenResumesConversation(t *testing.T) {
	db := b2OpenStore(t)
	b2SeedConversation(t, db, "c1", "/work/alpha", "Only chat", "hello", 100)
	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/alpha"})
	b2Size(t, model, 110, 30)
	b2OpenSessions(t, model)

	_, cmd := model.Update(b2KeyPress("enter"))
	require.NotNil(t, cmd, "opening a conversation returns the session command")
	require.Equal(t, 0, model.ModalDepth(), "the browser closes on open")
	require.Equal(t, "c1", model.Snapshot().Welcome.Session)
	require.True(t, model.WelcomeStatus().Configured)
}

func TestB2SessionResumeRunsInStoredProject(t *testing.T) {
	db := b2OpenStore(t)
	stored, launch := t.TempDir(), t.TempDir()
	b2SeedConversation(t, db, "c1", stored, "Only chat", "hello", 100)
	model := b2NewModel(t, app.Deps{
		Store: db, Catalog: modelCatalog(), Cwd: launch,
		Logger: slog.New(slog.DiscardHandler),
	})
	b2Size(t, model, 110, 30)
	b2OpenSessions(t, model)

	_, cmd := model.Update(b2KeyPress("enter"))
	require.NotNil(t, cmd, "opening a conversation returns the session command")
	_, _ = model.Update(cmd())
	require.Equal(t, stored, model.WelcomeStatus().Cwd,
		"a resumed session runs in its stored project, not the launch directory")
}

func TestB2SessionBrowserShowsLoadErrors(t *testing.T) {
	db := b2OpenStore(t)
	b2SeedConversation(t, db, "c1", "/work/alpha", "Only chat", "hello", 100)
	require.NoError(t, db.Close())

	model := b2NewModel(t, app.Deps{Store: db, Catalog: modelCatalog(), Cwd: "/work/alpha"})
	b2Size(t, model, 110, 30)
	b2OpenSessions(t, model)

	view := b2PlainView(model)
	require.Contains(t, view, "Error:")
	require.Contains(t, view, "closed")
	require.Equal(t, 1, model.ModalDepth(), "the browser stays open on errors")
}
