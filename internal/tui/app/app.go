package app

import (
	"context"
	"errors"
	"image"
	"log/slog"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/session"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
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
	Store          *store.Store
	Catalog        *models.Catalog
	Layout         paths.Layout
	Cwd            string
	ConfigDir      string
	ConfigPath     string
	ConfigFormat   string
	ConfigWarnings []string
	Executable     string
	Logger         *slog.Logger
	Team           string
	Model          string
	Thinking       string
	Prefs          *prefs.Display
	ConfigErr      error
	Usage          llm.Usage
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

type Model struct {
	deps Deps
	ctx  context.Context

	session    *session.Session
	sessionCwd string
	teamID     string
	gen        int
	events     *pump[agent.Event]
	team       *pump[client.TeamUpdate]
	stop       context.CancelFunc

	theme *theme.Theme
	md    *markdown.Renderer
	frame ui.Frame

	dark    bool
	display prefs.Display
	keys    *keymap.Map

	width, height int
	feed          *transcript.Feed
	view          *transcript.Viewport
	child         *childView
	agents        roster

	input input.Model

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
	focused      bool
	focusKnown   bool
	dead         bool

	modals       []overlay.Modal
	modalBox     ui.Rect
	modalContent ui.Rect

	highlight func(block transcript.Block, line int, text string) string

	issues         []*issue
	nextIssueID    int
	keymapIssue    int
	sessionIssues  []int
	failureRows    []int
	failuresArea   ui.Rect
	transcriptArea ui.Rect
	screen         Layout

	recipient string
	drafts    map[string]string
	queued    []string
	pending   []queuedPrompt
	mode      Mode
	timeline  []TimelineEntry

	historyDraft *historyStash

	cursor *tea.Cursor
}

type (
	sessionMsg struct {
		gen      int
		team     string
		model    string
		thinking string
		cwd      string
		session  *session.Session
		err      error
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
	m := &Model{
		deps: deps, ctx: ctx, theme: theme.New(true), dark: true,
		feed: transcript.NewFeed(), view: transcript.NewViewport(), agents: newRoster(),
		input: input.New(theme.New(true)), mode: ModeSmart,
		teamID: deps.Team, recipient: domainRoot, drafts: map[string]string{},
	}
	m.opening = deps.Model != "" || (deps.Catalog != nil && len(deps.Catalog.Refs()) > 0)
	m.loadDisplay()
	m.input.Reset()
	m.loadPromptHistory()
	m.setupInput()
	if deps.ConfigErr != nil {
		m.addIssue(IssueError, "configuration could not be loaded: "+deps.ConfigErr.Error(), true, nil)
	}
	for _, warning := range deps.ConfigWarnings {
		m.addIssue(IssueWarn, "configuration warning: "+warning, true, nil)
	}
	return m
}

func (m *Model) Init() tea.Cmd {
	var onboard tea.Cmd
	if m.deps.ConfigErr == nil && m.configNeeded() {
		onboard = m.openOnboardingModal()
	}
	return tea.Batch(tea.RequestBackgroundColor, m.open(m.deps.Team, m.deps.Model, m.deps.Thinking), onboard)
}

func (m *Model) open(team, model, thinking string) tea.Cmd {
	if model == "" && (m.deps.Catalog == nil || len(m.deps.Catalog.Refs()) == 0) {
		m.opening = false
		return nil
	}
	m.saveDraft()
	m.detach()
	old := m.session
	m.session, m.opening, m.child = nil, true, nil
	m.sessionCwd = ""
	m.dead = false
	m.recipient, m.teamID = domainRoot, team
	m.restoreDraft(domainRoot)
	m.gen++
	gen, events := m.gen, newPump[agent.Event]()
	m.events = events
	deps, ctx := m.deps, m.ctx
	return func() tea.Msg {
		if old != nil {
			closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
			old.Close(closing)
			cancel()
		}
		cwd := conversationCwd(ctx, deps.Store, team, deps.Cwd)
		opened, err := session.Open(ctx, session.Options{
			Team: team, Cwd: cwd, Model: model, Thinking: thinking, ConfigDir: deps.ConfigDir,
			Executable: deps.Executable, Layout: deps.Layout, Store: deps.Store, Catalog: deps.Catalog,
			Logger: deps.Logger, Observer: events.push,
		})
		return sessionMsg{gen: gen, team: team, model: model, thinking: thinking, cwd: cwd, session: opened, err: err}
	}
}

func conversationCwd(ctx context.Context, db *store.Store, team, fallback string) string {
	if team == "" || db == nil {
		return fallback
	}
	row, err := db.Q().GetTeam(ctx, team)
	if err != nil || row.Cwd == "" {
		return fallback
	}
	return row.Cwd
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
	m.saveDraft()
	m.session, m.opening, m.running, m.teamID = s, false, false, s.Team
	m.dead = false
	if mode, ok := m.sessionMode(); ok {
		m.mode = mode
	}
	m.input.SetCwd(m.cwd())
	m.queued = nil
	m.feed.Reset(s.Agent.Messages())
	m.view.Reset()
	m.highlight = nil
	m.agents = newRoster()
	m.child = nil
	m.recipient = domainRoot
	m.input.Reset()
	m.loadPromptHistory()
	for _, message := range s.Agent.Messages() {
		if text := typedText(message); text != "" {
			m.hydrateHistory(text)
		}
	}
	m.restoreDraft(domainRoot)
	for _, id := range m.sessionIssues {
		m.resolveIssue(id)
	}
	m.sessionIssues = m.sessionIssues[:0]
	ctx, stop := context.WithCancel(m.ctx)
	m.stop = stop
	m.team = newPump[client.TeamUpdate]()
	team, gen := m.team, m.gen
	go s.Member.WatchTeam(ctx, team.push)
	cmds := make([]tea.Cmd, 0, 3+len(s.Warnings))
	cmds = append(cmds, m.nextEvents(), m.nextTeam(), waitDone(gen, s))
	for _, warning := range s.Warnings {
		m.sessionIssues = append(m.sessionIssues,
			m.addIssue(IssueWarn, "session warning: "+warning, true, nil))
	}
	m.recordTimeline("session", domainRoot, s.Team, "open")
	if featureModeHook != nil {
		cmds = append(cmds, featureModeHook(m, m.Mode()))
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
	if cmd, handled := m.routeModalMouse(msg); handled {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.FocusMsg:
		m.focused, m.focusKnown = true, true
	case tea.BlurMsg:
		m.focused, m.focusKnown = false, true
	case tea.BackgroundColorMsg:
		m.setTerminalDark(msg.IsDark())
	case sessionMsg:
		return m, m.onSession(msg)
	case eventsMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		cmds := make([]tea.Cmd, 0, len(msg.events)+2)
		for _, event := range msg.events {
			if cmd := m.onEvent(event); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		cmds = append(cmds, m.nextEvents(), m.animate())
		return m, tea.Batch(cmds...)
	case teamMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m, tea.Batch(m.onTeam(msg.updates), m.nextTeam(), m.animate())
	case doneMsg:
		return m, m.onDone(msg)
	case childMsg:
		return m, m.onChild(msg)
	case sendMsg:
		return m, m.onSend(msg)
	case sessionsMsg:
		return m, m.openPicker(pickResume, "resume", msg.items, "")
	case toastMsg:
		if msg.until.IsZero() {
			msg.until = time.Now().Add(toastFor)
		}
		m.toast = toast(msg)
		return m, m.animate()
	case prefsSavedMsg:
		if msg.err != nil {
			m.addIssue(IssueError, "display preferences could not be saved: "+msg.err.Error(), true, func() tea.Cmd {
				return m.savePrefs()
			})
		}
		m.settingsSaveFinished(msg.err)
		return m, nil
	case tickMsg:
		return m, m.onTick()
	case closedMsg:
		return m, tea.Quit
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	case tea.PasteMsg:
		return m, m.inputUpdate(msg)
	case tea.MouseWheelMsg:
		m.onWheel(msg)
		return m, nil
	case tea.MouseClickMsg:
		return m, m.onClick(msg)
	}
	if cmd, handled := m.dispatchMessage(msg); handled {
		return m, cmd
	}
	if modal := m.modal(); modal != nil {
		if cmd, handled := m.handleModal(modal, msg); handled {
			return m, cmd
		}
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
		team, model, thinking := msg.team, msg.model, msg.thinking
		id := m.addIssue(IssueError, "session could not be opened: "+msg.err.Error(), true, func() tea.Cmd {
			return m.open(team, model, thinking)
		})
		m.sessionIssues = append(m.sessionIssues, id)
		m.recordTimeline("session", domainRoot, msg.err.Error(), "failed")
		return m.animate()
	}
	m.sessionCwd = msg.cwd
	return m.attach(msg.session)
}

func (m *Model) onDone(msg doneMsg) tea.Cmd {
	if msg.gen != m.gen || msg.err == nil || m.quitting {
		return nil
	}
	m.running, m.dead = false, true
	m.feed.Settle()
	team := m.teamID
	id := m.addIssue(IssueError, "kernel connection lost: "+msg.err.Error(), true, func() tea.Cmd {
		return m.open(team, "", "")
	})
	m.sessionIssues = append(m.sessionIssues, id)
	notify := m.notifyEvent(Notification{Kind: "failed", Title: "connection lost", Text: msg.err.Error()})
	m.recordLost(msg.err.Error())
	return tea.Batch(notify, m.animate())
}

func (m *Model) recordLost(detail string) {
	if n := len(m.timeline); n > 0 {
		last := &m.timeline[n-1]
		if last.Kind == "session" && last.Agent == domainRoot && last.Status == "lost" {
			if last.Text == "" {
				last.Text = detail
			}
			return
		}
	}
	m.recordTimeline("session", domainRoot, detail, "lost")
}

func (m *Model) sessionDead() bool { return m.dead && m.session != nil }

func (m *Model) refuseDeadSession() tea.Cmd {
	m.saveDraft()
	if m.latestIssue(func(existing *issue) bool { return existing.text == "kernel connection lost" }) == nil {
		team := m.teamID
		id := m.addIssue(IssueError, "kernel connection lost: the session is disconnected", true, func() tea.Cmd {
			return m.open(team, "", "")
		})
		m.sessionIssues = append(m.sessionIssues, id)
	}
	return m.notify("session disconnected, retry the failure to reconnect", toastWarn)
}

func (m *Model) SessionLost(err error) tea.Cmd {
	if err == nil {
		err = errors.New("connection lost")
	}
	return m.onDone(doneMsg{gen: m.gen, err: err})
}

func newToast(text string, level toastLevel) toastMsg {
	return toastMsg{text: text, level: level, until: time.Now().Add(toastFor)}
}

func (m *Model) notify(text string, level toastLevel) tea.Cmd {
	return func() tea.Msg { return newToast(text, level) }
}

func (m *Model) animate() tea.Cmd {
	if m.ticking || m.display.ReducedMotion || !m.moving() {
		return nil
	}
	m.ticking = true
	return tea.Tick(frameInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) moving() bool {
	if m.display.ReducedMotion {
		return false
	}
	if m.running || (m.opening && m.gen > 0) || m.agents.working() > 0 || m.toastActive() || m.onboardingBusy() {
		return true
	}
	return m.view.Animated(m.feed.Blocks()) || (m.child != nil && m.child.view.Animated(m.child.feed.Blocks()))
}

func (m *Model) onTick() tea.Cmd {
	m.ticking = false
	if m.display.ReducedMotion {
		return nil
	}
	m.tick++
	return m.animate()
}

func (m *Model) quit() tea.Cmd {
	if m.quitting {
		return nil
	}
	m.saveDraft()
	m.quitting = true
	m.detach()
	s, owns := m.session, m.ownsSession()
	return func() tea.Msg {
		if s != nil && owns {
			closing, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), closeTimeout)
			s.Close(closing)
			cancel()
		}
		return closedMsg{}
	}
}

func (m *Model) Shutdown(ctx context.Context) {
	m.saveDraft()
	m.detach()
	if m.session != nil && !m.quitting && m.ownsSession() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		m.session.Close(closing)
		cancel()
	}
}

func (m *Model) routeModalMouse(msg tea.Msg) (tea.Cmd, bool) {
	if m.modal() == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		if !m.modalBox.Empty() && !image.Pt(msg.X, msg.Y).In(m.modalBox) {
			return nil, true
		}
	case tea.MouseWheelMsg:
		if !m.modalBox.Empty() && !image.Pt(msg.X, msg.Y).In(m.modalBox) {
			return nil, true
		}
	}
	cmd, handled := m.routeModal(msg)
	if handled && !m.quitting {
		m.syncPermissionModal()
	}
	return cmd, handled
}

func (m *Model) store() *store.Store       { return m.deps.Store }
func (m *Model) layoutPaths() paths.Layout { return m.deps.Layout }
func (m *Model) cwd() string {
	if m.sessionCwd != "" {
		return m.sessionCwd
	}
	return m.deps.Cwd
}
func (m *Model) currentTeam() string { return m.teamID }

func (m *Model) ConfigDir() string { return m.deps.ConfigDir }
