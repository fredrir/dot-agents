package app

// Session browser: /sessions and the sessions keybinding open a paginated,
// searchable conversation list backed by the store's conversation queries.
// The modal owns its interaction; this file only loads pages, applies renames
// and hands the selected id to m.open.

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/sessions"
)

func init() {
	registerAction(keymap.Sessions, func(m *Model) tea.Cmd { return m.openSessionsBrowser() })
	registerCommand(palette.Item{Title: "/sessions", Value: "sessions"},
		func(m *Model) tea.Cmd { return m.openSessionsBrowser() })
	registerOverlay("sessions-open", func(m *Model, event overlay.Event) tea.Cmd {
		return m.onSessionsOpen(event)
	})
	registerMessage(func(m *Model, msg b2SessionsPageMsg) tea.Cmd {
		return m.onSessionsPage(msg)
	})
	registerMessage(func(m *Model, msg b2SessionsRenamedMsg) tea.Cmd {
		return m.onSessionsRenamed(msg)
	})
}

// b2SessionsBrowser adapts the sessions package to the app registry. It
// namespaces "open" and suppresses the notifications that already come with a
// loader command, so no other feature's overlay handler can see them.
type b2SessionsBrowser struct {
	list *sessions.Model
}

var _ overlay.Modal = (*b2SessionsBrowser)(nil)

func (b *b2SessionsBrowser) Kind() overlay.Kind              { return b.list.Kind() }
func (b *b2SessionsBrowser) Title() string                   { return b.list.Title() }
func (b *b2SessionsBrowser) Render(env overlay.Env) []string { return b.list.Render(env) }
func (b *b2SessionsBrowser) Footer(env overlay.Env) string   { return b.list.Footer(env) }
func (b *b2SessionsBrowser) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	return b.list.Cursor(env)
}

func (b *b2SessionsBrowser) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	event, cmd, handled := b.list.Handle(msg)
	switch event.Kind {
	case sessions.EventOpen:
		event.Kind = "sessions-open"
	case sessions.EventRename, sessions.EventSearch, sessions.EventFilter, sessions.EventPage:
		// The browser already returns the loader/renamer command for these; the
		// event is informational and must not reach a generic registry handler.
		event.Kind = ""
	}
	return event, cmd, handled
}

type b2SessionsPageMsg struct {
	modal    *b2SessionsBrowser
	items    []sessions.Item
	projects []sessions.Project
	total    int
	err      error
}

type b2SessionsRenamedMsg struct {
	modal *b2SessionsBrowser
	id    string
	name  string
	err   error
}

func b2SessionsBrowserIn(modals []overlay.Modal) *b2SessionsBrowser {
	for i := len(modals) - 1; i >= 0; i-- {
		if browser, ok := modals[i].(*b2SessionsBrowser); ok {
			return browser
		}
	}
	return nil
}

func (m *Model) openSessionsBrowser() tea.Cmd {
	if m.store() == nil {
		return m.notify("sessions need the kernel store", toastWarn)
	}
	if _, ok := m.modal().(*b2SessionsBrowser); ok {
		return nil
	}
	var browser *b2SessionsBrowser
	list := sessions.New(sessions.Options{
		Current:  m.currentTeam(),
		PageSize: sessions.DefaultPageSize,
		Loader: func(query sessions.Query) tea.Cmd {
			return m.loadSessionsPage(browser, query)
		},
		Renamer: func(id, name string) tea.Cmd {
			return m.renameConversation(browser, id, name)
		},
	})
	browser = &b2SessionsBrowser{list: list}
	cmds := []tea.Cmd{m.pushModal(browser)}
	if cmd := list.Load(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// loadSessionsPage translates the browser query into the paginated store
// query and returns one message with the rows, total and project filters.
func (m *Model) loadSessionsPage(browser *b2SessionsBrowser, query sessions.Query) tea.Cmd {
	store, ctx := m.store(), m.ctx
	if store == nil {
		return nil
	}
	return func() tea.Msg {
		rows, err := store.Q().ListConversationsPage(ctx, storedb.ListConversationsPageParams{
			Cwd: query.Project, Search: query.Search,
			Offset: int64(query.Offset), Limit: int64(query.Limit),
		})
		if err != nil {
			return b2SessionsPageMsg{modal: browser, err: err}
		}
		total, err := store.Q().CountConversations(ctx, storedb.CountConversationsParams{
			Cwd: query.Project, Search: query.Search,
		})
		if err != nil {
			return b2SessionsPageMsg{modal: browser, err: err}
		}
		projects, err := store.Q().ListConversationProjects(ctx)
		if err != nil {
			return b2SessionsPageMsg{modal: browser, err: err}
		}
		items := make([]sessions.Item, 0, len(rows))
		for _, row := range rows {
			items = append(items, sessions.Item{
				ID: row.ID, Name: row.Name, Preview: b2ConversationPreview(row),
				Project: row.Cwd, UpdatedAt: time.UnixMilli(row.UpdatedAt),
				Messages: int(row.Messages),
			})
		}
		available := make([]sessions.Project, 0, len(projects))
		for _, project := range projects {
			available = append(available, sessions.Project{
				Cwd: project.Cwd, Conversations: int(project.Conversations),
			})
		}
		return b2SessionsPageMsg{
			modal: browser, items: items, projects: available, total: int(total),
		}
	}
}

// b2ConversationPreview prefers the stored summary, then the typed opener and
// finally the first assistant reply.
func b2ConversationPreview(row storedb.ListConversationsPageRow) string {
	if text := strings.TrimSpace(row.Summary); text != "" {
		return text
	}
	for _, body := range []string{row.Opener, row.FirstReply} {
		if strings.TrimSpace(body) == "" {
			continue
		}
		if text := strings.TrimSpace(opener(body)); text != "" {
			return text
		}
	}
	return ""
}

func (m *Model) onSessionsPage(msg b2SessionsPageMsg) tea.Cmd {
	if msg.modal == nil || b2SessionsBrowserIn(m.modals) != msg.modal {
		return nil
	}
	if msg.err != nil {
		msg.modal.list.SetLoading(false)
		msg.modal.list.SetError(msg.err)
		return nil
	}
	msg.modal.list.SetProjects(msg.projects)
	msg.modal.list.SetTotal(msg.total)
	msg.modal.list.SetItems(msg.items)
	return nil
}

func (m *Model) renameConversation(browser *b2SessionsBrowser, id, name string) tea.Cmd {
	store, ctx := m.store(), m.ctx
	if store == nil || browser == nil {
		return nil
	}
	return func() tea.Msg {
		err := store.Q().RenameTeam(ctx, storedb.RenameTeamParams{ID: id, Name: name})
		return b2SessionsRenamedMsg{modal: browser, id: id, name: name, err: err}
	}
}

func (m *Model) onSessionsRenamed(msg b2SessionsRenamedMsg) tea.Cmd {
	if msg.err != nil {
		if msg.modal != nil && b2SessionsBrowserIn(m.modals) == msg.modal {
			msg.modal.list.SetError(msg.err)
		}
		m.addIssue(IssueError, "conversation could not be renamed", msg.err.Error(), true, func() tea.Cmd {
			return m.renameConversation(msg.modal, msg.id, msg.name)
		})
		return nil
	}
	if msg.modal == nil || b2SessionsBrowserIn(m.modals) != msg.modal {
		return nil
	}
	if cmd := msg.modal.list.Load(); cmd != nil {
		return tea.Batch(cmd, m.notify("conversation renamed", toastInfo))
	}
	return m.notify("conversation renamed", toastInfo)
}

// onSessionsOpen dismisses the browser and resumes the chosen conversation.
func (m *Model) onSessionsOpen(event overlay.Event) tea.Cmd {
	if strings.TrimSpace(event.Value) == "" {
		return nil
	}
	if _, ok := m.modal().(*b2SessionsBrowser); !ok {
		return nil
	}
	m.popModal()
	return m.open(event.Value, "", "")
}
