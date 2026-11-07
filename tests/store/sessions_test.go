package store_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type message struct {
	role   string
	origin string
	body   string
}

func userBody(text string) string {
	return `{"role":"user","parts":[{"kind":"text","text":"` + text + `"}]}`
}

func assistantBody(text string) string {
	return `{"role":"assistant","parts":[{"kind":"text","text":"` + text + `"}]}`
}

type conversation struct {
	id, cwd, name, summary string
	updated                int64
	messages               []message
}

func addConversation(t *testing.T, db *store.Store, spec conversation) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: spec.id, Cwd: spec.cwd, Now: spec.updated}); err != nil {
			return err
		}
		if spec.name != "" {
			if err := q.RenameTeam(ctx, storedb.RenameTeamParams{ID: spec.id, Name: spec.name}); err != nil {
				return err
			}
		}
		if spec.summary != "" {
			if err := q.SetTeamSummary(ctx, storedb.SetTeamSummaryParams{ID: spec.id, Summary: spec.summary}); err != nil {
				return err
			}
		}
		for seq, msg := range spec.messages {
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: spec.id, Seq: int64(seq + 1), TeamID: spec.id, AgentID: "a1",
				Role: msg.role, Origin: msg.origin, Body: msg.body, Now: spec.updated,
			}); err != nil {
				return err
			}
		}
		return nil
	}))
}

func TestConversationNameSummaryAndTouch(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	addConversation(t, db, conversation{
		id: "c1", cwd: "/work/alpha", updated: 10,
		messages: []message{{role: "user", body: userBody("hello")}},
	})

	team, err := db.Q().GetTeam(ctx, "c1")
	require.NoError(t, err)
	require.Empty(t, team.Name)
	require.Empty(t, team.Summary)

	require.NoError(t, db.Q().RenameTeam(ctx, storedb.RenameTeamParams{ID: "c1", Name: "Alpha design"}))
	require.NoError(t, db.Q().SetTeamSummary(ctx, storedb.SetTeamSummaryParams{ID: "c1", Summary: "A first reply"}))

	team, err = db.Q().GetTeam(ctx, "c1")
	require.NoError(t, err)
	require.Equal(t, "Alpha design", team.Name)
	require.Equal(t, "A first reply", team.Summary)
	require.Equal(t, int64(10), team.UpdatedAt, "rename must not reorder history")

	// Re-upserting (a session restart) keeps the user-facing metadata.
	require.NoError(t, db.Q().UpsertTeam(ctx, storedb.UpsertTeamParams{ID: "c1", Cwd: "/work/alpha", Now: 11}))
	team, err = db.Q().GetTeam(ctx, "c1")
	require.NoError(t, err)
	require.Equal(t, "Alpha design", team.Name)
	require.Equal(t, "A first reply", team.Summary)
	require.Equal(t, int64(11), team.UpdatedAt)

	require.NoError(t, db.Q().TouchTeam(ctx, storedb.TouchTeamParams{ID: "c1", Now: 20}))
	team, err = db.Q().GetTeam(ctx, "c1")
	require.NoError(t, err)
	require.Equal(t, int64(20), team.UpdatedAt)
}

func TestListConversationsPageFields(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	addConversation(t, db, conversation{
		id: "c1", cwd: "/work/alpha", name: "Alpha plan", summary: "Draft ready", updated: 100,
		messages: []message{
			// Task-origin messages are not the typed opener.
			{role: "user", origin: "task", body: userBody("internal task brief")},
			{role: "user", body: userBody("needle in the opener")},
			{role: "assistant", body: assistantBody("first assistant reply")},
			{role: "tool", body: `{"role":"tool","parts":[]}`},
		},
	})

	rows, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{Cwd: "", Search: "", Limit: 10, Offset: 0})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	row := rows[0]
	require.Equal(t, "c1", row.ID)
	require.Equal(t, "/work/alpha", row.Cwd)
	require.Equal(t, int64(100), row.UpdatedAt)
	require.Equal(t, "Alpha plan", row.Name)
	require.Equal(t, "Draft ready", row.Summary)
	require.Contains(t, row.Opener, "needle in the opener")
	require.Contains(t, row.FirstReply, "first assistant reply")
	require.Equal(t, int64(4), row.Messages)

	// The legacy query used by `chat --resume` keeps its shape and opener.
	legacy, err := db.Q().ListConversations(ctx, 10)
	require.NoError(t, err)
	require.Len(t, legacy, 1)
	require.Equal(t, "c1", legacy[0].ID)
	require.Equal(t, "/work/alpha", legacy[0].Cwd)
	require.Contains(t, legacy[0].Opener, "needle in the opener")
}

func TestListConversationsPageSearch(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	addConversation(t, db, conversation{
		id: "c1", cwd: "/work/alpha", name: "Alpha plan", updated: 100,
		messages: []message{{role: "user", body: userBody("opening line about needle")}},
	})
	addConversation(t, db, conversation{
		id: "c2", cwd: "/work/alpha", name: "Build logs", updated: 200,
		messages: []message{{role: "user", body: userBody("banana bread recipe")}},
	})
	addConversation(t, db, conversation{
		id: "c3", cwd: "/work/beta", name: "Beta notes", updated: 300,
		messages: []message{{role: "user", body: userBody("unrelated")}},
	})

	cases := []struct {
		name   string
		search string
		want   []string
	}{
		{"by name", "Alpha", []string{"c1"}},
		{"by name case insensitive", "beta", []string{"c3"}},
		{"by first user message", "needle", []string{"c1"}},
		{"by another opener", "banana", []string{"c2"}},
		{"no match", "missing", []string{}},
		{"empty search returns all", "", []string{"c3", "c2", "c1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{
				Cwd: "", Search: tc.search, Limit: 10, Offset: 0,
			})
			require.NoError(t, err)
			ids := make([]string, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.ID)
			}
			require.Equal(t, tc.want, ids)
		})
	}
}

func TestListConversationsPageProjectFilterAndPagination(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	addConversation(t, db, conversation{
		id: "c1", cwd: "/work/alpha", updated: 100,
		messages: []message{{role: "user", body: userBody("one")}},
	})
	addConversation(t, db, conversation{
		id: "c2", cwd: "/work/alpha", updated: 200,
		messages: []message{{role: "user", body: userBody("two")}},
	})
	addConversation(t, db, conversation{
		id: "c3", cwd: "/work/beta", updated: 300,
		messages: []message{{role: "user", body: userBody("three")}},
	})
	addConversation(t, db, conversation{
		id: "c4", cwd: "/work/beta", updated: 400,
		messages: []message{{role: "user", body: userBody("four")}},
	})
	addConversation(t, db, conversation{
		id: "c5", cwd: "/work/beta", updated: 500,
		messages: []message{{role: "user", body: userBody("five")}},
	})

	page, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{
		Cwd: "", Search: "", Limit: 2, Offset: 0,
	})
	require.NoError(t, err)
	require.Len(t, page, 2)
	require.Equal(t, "c5", page[0].ID)
	require.Equal(t, "c4", page[1].ID)

	page, err = db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{
		Cwd: "", Search: "", Limit: 2, Offset: 2,
	})
	require.NoError(t, err)
	require.Len(t, page, 2)
	require.Equal(t, "c3", page[0].ID)
	require.Equal(t, "c2", page[1].ID)

	page, err = db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{
		Cwd: "", Search: "", Limit: 2, Offset: 4,
	})
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, "c1", page[0].ID)

	alpha, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{
		Cwd: "/work/alpha", Search: "", Limit: 10, Offset: 0,
	})
	require.NoError(t, err)
	require.Len(t, alpha, 2)
	require.Equal(t, "c2", alpha[0].ID)
	require.Equal(t, "c1", alpha[1].ID)

	total, err := db.Q().CountConversations(ctx, storedb.CountConversationsParams{Cwd: "", Search: ""})
	require.NoError(t, err)
	require.Equal(t, int64(5), total)

	total, err = db.Q().CountConversations(ctx, storedb.CountConversationsParams{Cwd: "/work/alpha", Search: ""})
	require.NoError(t, err)
	require.Equal(t, int64(2), total)

	total, err = db.Q().CountConversations(ctx, storedb.CountConversationsParams{Cwd: "", Search: "four"})
	require.NoError(t, err)
	require.Equal(t, int64(1), total)

	total, err = db.Q().CountConversations(ctx, storedb.CountConversationsParams{Cwd: "/work/alpha", Search: "five"})
	require.NoError(t, err)
	require.Zero(t, total)
}

func TestListConversationsPageExcludesSessionsWithoutTranscripts(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	// "team" exists from seed but has no transcript rows; it must not be listed.
	addConversation(t, db, conversation{id: "c1", cwd: "/work/alpha", updated: 1})
	addConversation(t, db, conversation{
		id: "c2", cwd: "/work/alpha", updated: 2,
		messages: []message{{role: "user", body: userBody("present")}},
	})

	rows, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "c2", rows[0].ID)

	total, err := db.Q().CountConversations(ctx, storedb.CountConversationsParams{})
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
}

func TestListConversationProjects(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	addConversation(t, db, conversation{
		id: "c1", cwd: "/work/alpha", updated: 1,
		messages: []message{{role: "user", body: userBody("one")}},
	})
	addConversation(t, db, conversation{
		id: "c2", cwd: "/work/alpha", updated: 2,
		messages: []message{{role: "user", body: userBody("two")}},
	})
	addConversation(t, db, conversation{
		id: "c3", cwd: "/work/beta", updated: 3,
		messages: []message{{role: "user", body: userBody("three")}},
	})
	addConversation(t, db, conversation{id: "c4", cwd: "/work/alpha", updated: 4})

	projects, err := db.Q().ListConversationProjects(ctx)
	require.NoError(t, err)
	require.Equal(t, []storedb.ListConversationProjectsRow{
		{Cwd: "/work/alpha", Conversations: 2},
		{Cwd: "/work/beta", Conversations: 1},
	}, projects)
}

func TestConversationQueriesEmptyStore(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	rows, err := db.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{Limit: 10})
	require.NoError(t, err)
	require.Empty(t, rows)

	total, err := db.Q().CountConversations(ctx, storedb.CountConversationsParams{})
	require.NoError(t, err)
	require.Zero(t, total)

	projects, err := db.Q().ListConversationProjects(ctx)
	require.NoError(t, err)
	require.Empty(t, projects)
}
