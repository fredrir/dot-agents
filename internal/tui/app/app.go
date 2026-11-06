package app

import (
	"context"
	"log/slog"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/session"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	frameInterval = 80 * time.Millisecond
	toastFor      = 4 * time.Second
	closeTimeout  = 15 * time.Second
	wheelLines    = 3
)

type Deps struct {
	Store      *store.Store
	Catalog    *models.Catalog
	Layout     paths.Layout
	Cwd        string
	ConfigDir  string
	Executable string
	Logger     *slog.Logger
	Team       string
	Model      string
	Thinking   string
}

type toastLevel int

const (
	toastInfo toastLevel = iota
	toastWarn
	toastError
)

type toast struct {
	text  string
	level toastLevel
	until time.Time
}

// Model is the root of the TUI: one conversation feed, an optional subagent view, input and overlays.
type Model struct {
	deps Deps
	ctx  context.Context

	session *session.Session
	gen     int
	events  *pump[agent.Event]
	team    *pump[client.TeamUpdate]
	stop    context.CancelFunc

	theme *theme.Theme
	md    *markdown.Renderer
	frame ui.Frame

	width, height int
	feed          *transcript.Feed
	view          *transcript.Viewport
	child         *childView
	agents        roster

	input   input.Model
	palette palette.Model

	showThinking bool
	showTools    bool
	tick         int
	ticking      bool
	running      bool
	since        time.Time
	activity     string
	toast        toast
	opening      bool
	quitting     bool

	transcriptArea ui.Rect
	cursor         *tea.Cursor
}

type (
	sessionMsg struct {
		gen     int
		session *session.Session
		err     error
	}
	eventsMsg struct {
		gen    int
		events []agent.Event
	}
	teamMsg struct {
		gen     int
		updates []client.TeamUpdate
	}
	doneMsg struct {
		gen int
		err error
	}
	tickMsg     struct{}
	toastMsg    toast
	closedMsg   struct{}
	sessionsMsg struct{ items []palette.Item }
)

func New(ctx context.Context, deps Deps) *Model {
	t := theme.New(true)
	return &Model{
		deps: deps, ctx: ctx, theme: t, md: markdown.New(t),
		feed: transcript.NewFeed(), view: transcript.NewViewport(), agents: newRoster(),
		input: input.New(t), opening: true,
	}
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.open(m.deps.Team, m.deps.Model, m.deps.Thinking))
}

// open boots a session for team, or a new one, closing the current session first.
func (m *Model) open(team, model, thinking string) tea.Cmd {
	if model == "" && len(m.deps.Catalog.Refs()) == 0 {
		m.opening = false
		return nil
	}
	m.detach()
	old := m.session
	m.session, m.opening, m.child = nil, true, nil
	m.gen++
	gen, events := m.gen, newPump[agent.Event]()
	m.events = events
	deps := m.deps
	return func() tea.Msg {
		if old != nil {
			closing, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), closeTimeout)
			old.Close(closing)
			cancel()
		}
		opened, err := session.Open(m.ctx, session.Options{
			Team: team, Cwd: deps.Cwd, Model: model, Thinking: thinking, ConfigDir: deps.ConfigDir,
			Executable: deps.Executable, Layout: deps.Layout, Store: deps.Store, Catalog: deps.Catalog,
			Logger: deps.Logger, Observer: events.push,
		})
		return sessionMsg{gen: gen, session: opened, err: err}
	}
}

func (m *Model) detach() {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	if m.events != nil {
		m.events.close()
	}
	if m.team != nil {
		m.team.close()
	}
}

func (m *Model) attach(s *session.Session) tea.Cmd {
	m.session, m.opening, m.running = s, false, false
	m.feed.Reset(s.Agent.Messages())
	m.view.Reset()
	m.agents = newRoster()
	m.input.Reset()
	for _, message := range s.Agent.Messages() {
		if text := typedText(message); text != "" {
			m.input.Remember(text)
		}
	}
	ctx, stop := context.WithCancel(m.ctx)
	m.stop = stop
	m.team = newPump[client.TeamUpdate]()
	team, gen := m.team, m.gen
	go s.Member.WatchTeam(ctx, team.push)
	cmds := make([]tea.Cmd, 0, 3+len(s.Warnings))
	cmds = append(cmds, m.nextEvents(), m.nextTeam(), waitDone(gen, s))
	for _, warning := range s.Warnings {
		cmds = append(cmds, m.notify(warning, toastWarn))
	}
	return tea.Batch(cmds...)
}

func (m *Model) nextEvents() tea.Cmd {
	gen := m.gen
	return m.events.next(func(events []agent.Event) tea.Msg { return eventsMsg{gen: gen, events: events} })
}

func (m *Model) nextTeam() tea.Cmd {
	gen := m.gen
	return m.team.next(func(updates []client.TeamUpdate) tea.Msg { return teamMsg{gen: gen, updates: updates} })
}

func waitDone(gen int, s *session.Session) tea.Cmd {
	return func() tea.Msg { return doneMsg{gen: gen, err: s.Err()} }
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.setTheme(msg.IsDark())
	case sessionMsg:
		return m, m.onSession(msg)
	case eventsMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		for _, event := range msg.events {
			m.onEvent(event)
		}
		return m, tea.Batch(m.nextEvents(), m.animate())
	case teamMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m, tea.Batch(m.onTeam(msg.updates), m.nextTeam(), m.animate())
	case doneMsg:
		if msg.gen == m.gen && msg.err != nil && !m.quitting {
			return m, m.notify("kernel connection lost", toastError)
		}
	case childMsg:
		return m, m.onChild(msg)
	case sessionsMsg:
		m.openPicker(pickResume, "resume", msg.items, "")
	case toastMsg:
		m.toast = toast(msg)
		return m, m.animate()
	case tickMsg:
		return m, m.onTick()
	case closedMsg:
		return m, tea.Quit
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	case tea.MouseWheelMsg:
		m.onWheel(msg)
	case tea.MouseClickMsg:
		m.onClick(msg)
	case tea.PasteMsg:
		return m, m.input.Update(msg)
	}
	return m, nil
}

func (m *Model) onSession(msg sessionMsg) tea.Cmd {
	if msg.gen != m.gen {
		if msg.session != nil {
			go msg.session.Close(context.WithoutCancel(m.ctx))
		}
		return nil
	}
	if msg.err != nil {
		m.opening = false
		return m.notify(msg.err.Error(), toastError)
	}
	return m.attach(msg.session)
}

func (m *Model) setTheme(dark bool) {
	m.theme = theme.New(dark)
	m.md = markdown.New(m.theme)
	m.input.SetTheme(m.theme)
}

func (m *Model) notify(text string, level toastLevel) tea.Cmd {
	return func() tea.Msg { return toastMsg{text: text, level: level, until: time.Now().Add(toastFor)} }
}

// animate keeps a single frame ticker alive while anything on screen moves.
func (m *Model) animate() tea.Cmd {
	if m.ticking || !m.moving() {
		return nil
	}
	m.ticking = true
	return tea.Tick(frameInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) moving() bool {
	if m.running || m.opening || m.agents.working() > 0 || time.Now().Before(m.toast.until) {
		return true
	}
	return m.view.Animated(m.feed.Blocks()) || (m.child != nil && m.child.view.Animated(m.child.feed.Blocks()))
}

func (m *Model) onTick() tea.Cmd {
	m.ticking = false
	m.tick++
	return m.animate()
}

func (m *Model) quit() tea.Cmd {
	if m.quitting {
		return nil
	}
	m.quitting = true
	m.detach()
	s := m.session
	return func() tea.Msg {
		if s != nil {
			closing, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), closeTimeout)
			s.Close(closing)
			cancel()
		}
		return closedMsg{}
	}
}

// Shutdown closes a session left open when the program ends without quitting through the UI.
func (m *Model) Shutdown(ctx context.Context) {
	m.detach()
	if m.session != nil && !m.quitting {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		m.session.Close(closing)
		cancel()
	}
}
