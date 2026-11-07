package app

// Global transcript search (/find). The search itself is the store's FTS5 API;
// this dialog only owns the query, filters and result list. Every store call
// runs inside a tea.Cmd, and results carry a generation token so a slow query
// can never replace a newer one.
//
// The modal never touches the composer. Closing it returns focus (and the
// cursor) to the composer with its draft intact.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	findAllPageSize   = 50
	findAllDebounce   = 80 * time.Millisecond
	findAllOpenEvent  = "findall-open"
	findAllQueryWidth = 2 // "› "
	findAllDot        = ", "
)

// findAllTarget is what Enter opens. It carries both the conversation and the
// best transcript row so a future seq-aware viewport can jump exactly; this
// build can only reveal the matching text in the current root session.
type findAllTarget struct {
	TeamID     string
	SessionID  string
	AgentID    string
	AgentLabel string
	Seq        int64
	Snippet    string
	Query      string
}

type findAllAgentOption struct {
	ID    string
	Label string
}

// findAllFilters are pushed to the store where the API supports them. The
// grouped conversation view has no agent/role/session parameters, so those
// filters are reset when it is active.
type findAllFilters struct {
	currentProject bool
	agent          string
	role           string
	currentSession bool
}

type findAllHit struct {
	SessionID    string
	TeamID       string
	AgentID      string
	AgentLabel   string
	SessionLabel string
	Project      string
	Role         string
	Origin       string
	Seq          int64
	Snippet      string
	CreatedAt    int64
	Rank         int
	Truncated    bool
}

type findAllConversation struct {
	TeamID      string
	SessionID   string
	Name        string
	Project     string
	Snippet     string
	Hits        int
	UpdatedAt   int64
	BestSeq     int64
	BestSession string
	Score       float64
	Truncated   bool
}

type findAllModal struct {
	model *Model

	query string
	caret int
	focus int

	filters findAllFilters
	grouped bool

	// agents learns agent ids/labels from completed searches so the agent
	// filter can offer exact store values without a global agent query.
	agents []findAllAgentOption

	gen      int
	loading  bool
	searched bool
	err      error

	hits          []findAllHit
	conversations []findAllConversation
	total         int
	offset        int
	selected      int
	truncated     bool
	maxed         bool
}

var _ overlay.Modal = (*findAllModal)(nil)

func (f *findAllModal) Kind() overlay.Kind { return overlay.Full }
func (f *findAllModal) Title() string      { return "Find" }

type findAllDebounceMsg struct {
	modal *findAllModal
	gen   int
}

type findAllResultsMsg struct {
	modal         *findAllModal
	gen           int
	grouped       bool
	offset        int
	hits          []findAllHit
	conversations []findAllConversation
	agents        []findAllAgentOption
	total         int
	truncated     bool
	maxed         bool
	err           error
}

func init() {
	registerCommand(palette.Item{Title: "/find", Hint: "all transcripts", Value: "find"},
		func(m *Model) tea.Cmd { return m.openFindAll() })
	registerCommand(palette.Item{Title: "/search-all", Hint: "all transcripts", Value: "search-all"},
		func(m *Model) tea.Cmd { return m.openFindAll() })
	registerOverlay(findAllOpenEvent, func(m *Model, event overlay.Event) tea.Cmd {
		return m.findAllOpen(event)
	})
	registerMessage(func(m *Model, msg findAllDebounceMsg) tea.Cmd {
		if msg.modal == nil || m.modal() != msg.modal || msg.modal.gen != msg.gen || !msg.modal.loading {
			return nil
		}
		return m.findAllSearch(msg.modal, msg.gen)
	})
	registerMessage(func(m *Model, msg findAllResultsMsg) tea.Cmd {
		if msg.modal == nil || m.modal() != msg.modal || msg.modal.gen != msg.gen {
			return nil
		}
		return msg.modal.apply(msg)
	})
}

func (m *Model) openFindAll() tea.Cmd {
	if m.store() == nil {
		return m.notify("find needs the kernel store", toastWarn)
	}
	if m.modal() != nil {
		return nil
	}
	find := &findAllModal{model: m}
	for _, view := range m.agents.list() {
		label := "root"
		if view.Depth > 0 {
			label = textsafe.OneLine(view.Name)
			if label == "" {
				label = findAllShortID(view.ID)
			}
		}
		find.agents = append(find.agents, findAllAgentOption{ID: view.ID, Label: label})
	}
	sort.SliceStable(find.agents, func(i, j int) bool {
		if find.agents[i].Label == find.agents[j].Label {
			return find.agents[i].ID < find.agents[j].ID
		}
		return find.agents[i].Label < find.agents[j].Label
	})
	return m.pushModal(find)
}

// Handle owns every key, paste and mouse event while the dialog is focused.
func (f *findAllModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return f.handleKey(msg)
	case tea.PasteMsg:
		f.focus = findAllFocusQuery
		f.insert(msg.Content)
		return overlay.Event{}, f.refresh(true), true
	case tea.MouseWheelMsg:
		delta := 1
		if msg.Button == tea.MouseWheelUp {
			delta = -1
		}
		return overlay.Event{}, f.move(delta), true
	case tea.MouseClickMsg:
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

const (
	findAllFocusQuery = iota
	findAllFocusProject
	findAllFocusAgent
	findAllFocusRole
	findAllFocusSession
)

func (f *findAllModal) focusCount() int {
	if f.grouped {
		return 2 // query and project; SearchSessions has no other filters
	}
	return 5
}

func (f *findAllModal) handleKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	switch msg.String() {
	case "esc", "ctrl+c":
		return overlay.Close(), nil, true
	case "tab":
		f.focus = (f.focus + 1) % f.focusCount()
		return overlay.Event{}, nil, true
	case "shift+tab":
		f.focus = (f.focus - 1 + f.focusCount()) % f.focusCount()
		return overlay.Event{}, nil, true
	case "up":
		return overlay.Event{}, f.move(-1), true
	case "down":
		return overlay.Event{}, f.move(1), true
	case "pgup":
		return overlay.Event{}, f.page(-1), true
	case "pgdown":
		return overlay.Event{}, f.page(1), true
	case "home", "ctrl+home":
		return overlay.Event{}, f.home(), true
	case "end", "ctrl+end":
		return overlay.Event{}, f.end(), true
	case "[", "ctrl+left":
		return overlay.Event{}, f.page(-1), true
	case "]", "ctrl+right":
		return overlay.Event{}, f.page(1), true
	case "ctrl+r":
		return overlay.Event{}, f.retry(), true
	case "ctrl+g":
		return overlay.Event{}, f.toggleGroup(), true
	case "/":
		f.focus = findAllFocusQuery
		return overlay.Event{}, nil, true
	case "left":
		if f.focus != findAllFocusQuery {
			return overlay.Event{}, f.cycleFilter(-1), true
		}
		if f.caret > 0 {
			f.caret--
		}
		return overlay.Event{}, nil, true
	case "right":
		if f.focus != findAllFocusQuery {
			return overlay.Event{}, f.cycleFilter(1), true
		}
		if f.caret < len([]rune(f.query)) {
			f.caret++
		}
		return overlay.Event{}, nil, true
	case "enter":
		if f.focus != findAllFocusQuery {
			return overlay.Event{}, f.cycleFilter(1), true
		}
		if target, ok := f.selectedTarget(); ok {
			return overlay.Event{Kind: findAllOpenEvent, Data: target}, nil, true
		}
		return overlay.Event{}, nil, true
	case "backspace", "ctrl+h":
		if f.focus == findAllFocusQuery {
			f.backspace()
			return overlay.Event{}, f.refresh(true), true
		}
		return overlay.Event{}, nil, true
	case "delete":
		if f.focus == findAllFocusQuery {
			f.deleteForward()
			return overlay.Event{}, f.refresh(true), true
		}
		return overlay.Event{}, nil, true
	case "ctrl+u":
		f.focus = findAllFocusQuery
		f.query, f.caret = "", 0
		return overlay.Event{}, f.refresh(true), true
	case "ctrl+w":
		if f.focus == findAllFocusQuery {
			f.deleteWord()
			return overlay.Event{}, f.refresh(true), true
		}
		return overlay.Event{}, nil, true
	case "space", " ":
		if f.focus == findAllFocusQuery {
			f.insert(" ")
			return overlay.Event{}, f.refresh(true), true
		}
		return overlay.Event{}, f.cycleFilter(1), true
	default:
		if msg.Text != "" && msg.Mod&^tea.ModShift == 0 {
			f.focus = findAllFocusQuery
			f.insert(msg.Text)
			return overlay.Event{}, f.refresh(true), true
		}
		if msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) != 0 {
			return overlay.Event{}, nil, false
		}
		return overlay.Event{}, nil, true
	}
}

func (f *findAllModal) insert(text string) {
	text = findAllInputText(text)
	if text == "" {
		return
	}
	runes := []rune(f.query)
	caret := min(max(f.caret, 0), len(runes))
	f.query = string(runes[:caret]) + text + string(runes[caret:])
	f.caret = caret + len([]rune(text))
}

func (f *findAllModal) backspace() {
	runes := []rune(f.query)
	if f.caret <= 0 || len(runes) == 0 {
		return
	}
	caret := min(f.caret, len(runes))
	f.query = string(runes[:caret-1]) + string(runes[caret:])
	f.caret = caret - 1
}

func (f *findAllModal) deleteForward() {
	runes := []rune(f.query)
	if f.caret < 0 || f.caret >= len(runes) {
		return
	}
	f.query = string(runes[:f.caret]) + string(runes[f.caret+1:])
}

func (f *findAllModal) deleteWord() {
	runes := []rune(f.query)
	caret := min(max(f.caret, 0), len(runes))
	start := caret
	for start > 0 && runes[start-1] == ' ' {
		start--
	}
	for start > 0 && runes[start-1] != ' ' {
		start--
	}
	f.query = string(runes[:start]) + string(runes[caret:])
	f.caret = start
}

// findAllInputText removes terminal escapes and keeps the query on one line.
func findAllInputText(text string) string {
	text = textsafe.Display(text)
	text = strings.ReplaceAll(text, "\r", " ")
	text = strings.ReplaceAll(text, "\n", " ")
	text = strings.ReplaceAll(text, "\t", " ")
	return text
}

// refresh invalidates older results and schedules a debounced search. Page and
// filter changes reset the page; typing does too, so a new query starts at the
// best-ranked hits.
func (f *findAllModal) refresh(reset bool) tea.Cmd {
	f.gen++
	if reset {
		f.offset, f.selected = 0, 0
	}
	f.err = nil
	if strings.TrimSpace(f.query) == "" {
		f.loading, f.searched = false, false
		f.hits, f.conversations = nil, nil
		f.total, f.truncated, f.maxed = 0, false, false
		return nil
	}
	f.loading = true
	gen := f.gen
	return tea.Tick(findAllDebounce, func(time.Time) tea.Msg {
		return findAllDebounceMsg{modal: f, gen: gen}
	})
}

// immediate runs a search now, for paging and retry. It still increments the
// generation so any in-flight debounce or result is discarded.
func (f *findAllModal) immediate() tea.Cmd {
	f.gen++
	f.err = nil
	if strings.TrimSpace(f.query) == "" {
		f.loading, f.searched = false, false
		f.hits, f.conversations = nil, nil
		f.total, f.truncated, f.maxed = 0, false, false
		return nil
	}
	f.loading = true
	return f.model.findAllSearch(f, f.gen)
}

func (f *findAllModal) retry() tea.Cmd {
	if strings.TrimSpace(f.query) == "" {
		return nil
	}
	return f.immediate()
}

func (f *findAllModal) toggleGroup() tea.Cmd {
	f.grouped = !f.grouped
	f.offset, f.selected = 0, 0
	if f.focus >= f.focusCount() {
		f.focus = f.focusCount() - 1
	}
	if f.grouped {
		f.filters.agent, f.filters.role, f.filters.currentSession = "", "", false
	}
	return f.refresh(false)
}

func (f *findAllModal) cycleFilter(delta int) tea.Cmd {
	changed := false
	switch f.focus {
	case findAllFocusProject:
		f.filters.currentProject = !f.filters.currentProject
		changed = true
	case findAllFocusAgent:
		options := f.agentOptions()
		index := 0
		for i, option := range options {
			if option.ID == f.filters.agent {
				index = i
				break
			}
		}
		index = (index + delta) % len(options)
		if index < 0 {
			index += len(options)
		}
		f.filters.agent = options[index].ID
		changed = true
	case findAllFocusRole:
		roles := []string{"", "user", "assistant", "tool"}
		index := 0
		for i, role := range roles {
			if role == f.filters.role {
				index = i
				break
			}
		}
		index = (index + delta) % len(roles)
		if index < 0 {
			index += len(roles)
		}
		f.filters.role = roles[index]
		changed = true
	case findAllFocusSession:
		if f.model.currentTeam() == "" {
			return nil
		}
		f.filters.currentSession = !f.filters.currentSession
		changed = true
	}
	if !changed {
		return nil
	}
	return f.refresh(true)
}

func (f *findAllModal) agentOptions() []findAllAgentOption {
	options := make([]findAllAgentOption, 0, len(f.agents)+1)
	options = append(options, findAllAgentOption{Label: "all"})
	options = append(options, f.agents...)
	return options
}

func (f *findAllModal) agentLabel() string {
	if f.filters.agent == "" {
		return "all"
	}
	for _, option := range f.agents {
		if option.ID == f.filters.agent {
			return option.Label
		}
	}
	return "all"
}

func (f *findAllModal) itemCount() int {
	if f.grouped {
		return len(f.pageConversations())
	}
	return len(f.hits)
}

func (f *findAllModal) pageCount() int {
	total := f.total
	if f.grouped {
		total = len(f.conversations)
	}
	return max((total+f.pageSize()-1)/f.pageSize(), 1)
}

func (f *findAllModal) pageSize() int {
	return findAllPageSize
}

func (f *findAllModal) pageNumber() int {
	page := f.offset/f.pageSize() + 1
	return clamp(page, 1, f.pageCount())
}

func (f *findAllModal) pageConversations() []findAllConversation {
	if len(f.conversations) == 0 {
		return nil
	}
	start := min(max(f.offset, 0), len(f.conversations))
	end := min(start+f.pageSize(), len(f.conversations))
	return f.conversations[start:end]
}

func (f *findAllModal) clampSelected() {
	count := f.itemCount()
	if count <= 0 {
		f.selected = 0
		return
	}
	f.selected = clamp(f.selected, 0, count-1)
}

func (f *findAllModal) apply(msg findAllResultsMsg) tea.Cmd {
	f.loading = false
	f.searched = true
	if msg.err != nil {
		f.err = msg.err
		f.hits, f.conversations = nil, nil
		f.total, f.truncated, f.maxed = 0, false, false
		return nil
	}
	f.err = nil
	f.grouped = msg.grouped
	if msg.grouped {
		f.conversations = msg.conversations
	} else {
		f.hits = msg.hits
	}
	f.total = msg.total
	f.truncated, f.maxed = msg.truncated, msg.maxed
	f.mergeAgents(msg.agents)
	if !f.grouped && f.total > 0 && f.offset >= f.total {
		f.offset = ((f.total - 1) / f.pageSize()) * f.pageSize()
		f.selected = 0
		return f.immediate()
	}
	f.clampSelected()
	return nil
}

func (f *findAllModal) mergeAgents(options []findAllAgentOption) {
	index := make(map[string]int, len(f.agents)+len(options))
	for i, option := range f.agents {
		index[option.ID] = i
	}
	for _, option := range options {
		if option.ID == "" {
			continue
		}
		if i, ok := index[option.ID]; ok {
			if option.Label != "" {
				f.agents[i].Label = option.Label
			}
			continue
		}
		index[option.ID] = len(f.agents)
		f.agents = append(f.agents, option)
	}
	sort.SliceStable(f.agents, func(i, j int) bool {
		if f.agents[i].Label == f.agents[j].Label {
			return f.agents[i].ID < f.agents[j].ID
		}
		return f.agents[i].Label < f.agents[j].Label
	})
}

func (f *findAllModal) move(delta int) tea.Cmd {
	count := f.itemCount()
	if count == 0 {
		return nil
	}
	next := f.selected + delta
	if next < 0 {
		if f.offset > 0 {
			f.offset = max(f.offset-f.pageSize(), 0)
			f.selected = f.pageSize() - 1
			if f.grouped {
				f.clampSelected()
				return nil
			}
			return f.immediate()
		}
		return nil
	}
	if next >= count {
		if f.offset+count < f.total {
			f.offset += f.pageSize()
			f.selected = 0
			if f.grouped {
				return nil
			}
			return f.immediate()
		}
		return nil
	}
	f.selected = next
	return nil
}

func (f *findAllModal) page(delta int) tea.Cmd {
	pages := f.pageCount()
	current := f.offset / f.pageSize()
	next := clamp(current+delta, 0, pages-1)
	if next == current {
		return nil
	}
	f.offset = next * f.pageSize()
	f.selected = 0
	if f.grouped {
		f.clampSelected()
		return nil
	}
	return f.immediate()
}

func (f *findAllModal) home() tea.Cmd {
	if f.offset == 0 {
		f.selected = 0
		return nil
	}
	f.offset, f.selected = 0, 0
	if f.grouped {
		return nil
	}
	return f.immediate()
}

func (f *findAllModal) end() tea.Cmd {
	f.offset = (f.pageCount() - 1) * f.pageSize()
	f.selected = max(f.itemCount()-1, 0)
	if f.grouped {
		f.clampSelected()
		return nil
	}
	return f.immediate()
}

func (f *findAllModal) selectedTarget() (findAllTarget, bool) {
	if f.grouped {
		items := f.pageConversations()
		if f.selected < 0 || f.selected >= len(items) {
			return findAllTarget{}, false
		}
		item := items[f.selected]
		session := item.BestSession
		if session == "" {
			session = item.TeamID
		}
		return findAllTarget{
			TeamID: item.TeamID, SessionID: session, Seq: item.BestSeq,
			Snippet: item.Snippet, Query: f.query,
		}, true
	}
	if f.selected < 0 || f.selected >= len(f.hits) {
		return findAllTarget{}, false
	}
	hit := f.hits[f.selected]
	return findAllTarget{
		TeamID: hit.TeamID, SessionID: hit.SessionID, AgentID: hit.AgentID,
		AgentLabel: hit.AgentLabel, Seq: hit.Seq, Snippet: hit.Snippet, Query: f.query,
	}, true
}

// findAllSearch executes one search. It is always called from a tea.Cmd; no
// store access happens in Update, Handle or Render.
func (m *Model) findAllSearch(f *findAllModal, gen int) tea.Cmd {
	db, ctx := m.store(), m.ctx
	query := strings.TrimSpace(f.query)
	grouped := f.grouped
	filters := f.filters
	offset := f.offset
	currentCwd := m.cwd()
	currentTeam := m.currentTeam()
	if db == nil {
		return func() tea.Msg {
			return findAllResultsMsg{
				modal: f, gen: gen, grouped: grouped, offset: offset,
				err: errors.New("search store is not available"),
			}
		}
	}
	return func() tea.Msg {
		if grouped {
			return m.findAllConversations(db, ctx, f, gen, query, filters, offset, currentCwd)
		}
		sq := store.SearchQuery{Text: query, Limit: findAllPageSize, Offset: offset}
		if filters.currentProject && currentCwd != "" {
			sq.Cwd = currentCwd
		}
		if filters.agent != "" {
			sq.Agent = filters.agent
		}
		if filters.role != "" {
			sq.Role = filters.role
		}
		if filters.currentSession && currentTeam != "" {
			sq.Session = currentTeam
		}
		hits, total, err := db.SearchTranscripts(ctx, sq)
		if err != nil {
			return findAllResultsMsg{modal: f, gen: gen, grouped: false, offset: offset, err: err}
		}
		return findAllMessageResults(db, ctx, f, gen, offset, hits, total)
	}
}

func (m *Model) findAllConversations(db *store.Store, ctx context.Context, f *findAllModal, gen int,
	query string, filters findAllFilters, offset int, currentCwd string,
) tea.Msg {
	hits, err := db.SearchSessions(ctx, query, store.MaxSessionSearchLimit)
	if err != nil {
		return findAllResultsMsg{modal: f, gen: gen, grouped: true, offset: offset, err: err}
	}
	conversations := make([]findAllConversation, 0, len(hits))
	truncated := false
	for _, hit := range hits {
		if filters.currentProject && currentCwd != "" && hit.Cwd != currentCwd {
			continue
		}
		if hit.Truncated {
			truncated = true
		}
		name := textsafe.OneLine(hit.Name)
		if name == "" {
			name = findAllShortID(hit.TeamID)
		}
		conversations = append(conversations, findAllConversation{
			TeamID: hit.TeamID, SessionID: hit.SessionID, Name: name,
			Project: findAllProject(hit.Cwd), Snippet: hit.Snippet, Hits: hit.Hits,
			UpdatedAt: hit.UpdatedAt, BestSeq: hit.BestSeq, BestSession: hit.BestSessionID,
			Score: hit.Score, Truncated: hit.Truncated,
		})
	}
	return findAllResultsMsg{
		modal: f, gen: gen, grouped: true, offset: offset,
		conversations: conversations, total: len(conversations),
		truncated: truncated, maxed: len(hits) >= store.MaxSessionSearchLimit,
	}
}

// findAllMessageResults resolves the project, session and agent names for one
// page of hits. Metadata failures degrade to short ids; they never hide hits.
func findAllMessageResults(db *store.Store, ctx context.Context, f *findAllModal, gen int,
	offset int, hits []store.SearchHit, total int,
) tea.Msg {
	agentIDs := make([]string, 0, len(hits))
	teamIDs := make([]string, 0, len(hits))
	seenAgents := make(map[string]bool, len(hits))
	seenTeams := make(map[string]bool, len(hits))
	for _, hit := range hits {
		if hit.AgentID != "" && !seenAgents[hit.AgentID] {
			seenAgents[hit.AgentID] = true
			agentIDs = append(agentIDs, hit.AgentID)
		}
		if hit.TeamID != "" && !seenTeams[hit.TeamID] {
			seenTeams[hit.TeamID] = true
			teamIDs = append(teamIDs, hit.TeamID)
		}
	}
	agentRows, _ := db.Q().ListAgentsByIDs(ctx, agentIDs)
	for _, row := range agentRows {
		if row.TeamID != "" && !seenTeams[row.TeamID] {
			seenTeams[row.TeamID] = true
			teamIDs = append(teamIDs, row.TeamID)
		}
	}
	teams := make(map[string]findAllTeamMeta, len(teamIDs))
	for _, id := range teamIDs {
		row, err := db.Q().GetTeam(ctx, id)
		if err != nil {
			teams[id] = findAllTeamMeta{}
			continue
		}
		name := textsafe.OneLine(row.Name)
		teams[id] = findAllTeamMeta{name: name, project: findAllProject(row.Cwd)}
	}
	labelCounts := make(map[string]int, len(agentRows))
	for _, row := range agentRows {
		labelCounts[findAllAgentName(row)]++
	}
	agentLabels := make(map[string]string, len(agentRows))
	options := make([]findAllAgentOption, 0, len(agentRows))
	for _, row := range agentRows {
		label := findAllAgentName(row)
		if labelCounts[label] > 1 {
			if project := teams[row.TeamID].project; project != "" {
				label += findAllDot + project
			} else {
				label += findAllDot + findAllShortID(row.TeamID)
			}
		}
		agentLabels[row.ID] = label
		options = append(options, findAllAgentOption{ID: row.ID, Label: label})
	}
	out := make([]findAllHit, 0, len(hits))
	truncated := total > store.MaxRankedMatches
	for _, hit := range hits {
		agentLabel := agentLabels[hit.AgentID]
		if agentLabel == "" {
			agentLabel = findAllShortID(hit.AgentID)
		}
		team := teams[hit.TeamID]
		sessionLabel := team.name
		if sessionLabel == "" {
			sessionLabel = findAllShortID(hit.SessionID)
		}
		if hit.Truncated {
			truncated = true
		}
		out = append(out, findAllHit{
			SessionID: hit.SessionID, TeamID: hit.TeamID, AgentID: hit.AgentID,
			AgentLabel: agentLabel, SessionLabel: sessionLabel, Project: team.project,
			Role: hit.Role, Origin: hit.Origin, Seq: hit.Seq, Snippet: hit.Snippet,
			CreatedAt: hit.CreatedAt, Rank: hit.Rank, Truncated: hit.Truncated,
		})
	}
	return findAllResultsMsg{
		modal: f, gen: gen, grouped: false, offset: offset, hits: out, agents: options,
		total: total, truncated: truncated,
	}
}

type findAllTeamMeta struct {
	name    string
	project string
}

func findAllAgentName(row storedb.Agent) string {
	if row.Mode == "root" || row.Depth == 0 {
		return "root"
	}
	if name := textsafe.OneLine(row.Name); name != "" {
		return name
	}
	if path := textsafe.OneLine(row.Path); path != "" {
		return path
	}
	return findAllShortID(row.ID)
}

func findAllProject(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	clean := filepath.Clean(cwd)
	base := filepath.Base(clean)
	if base == "." || base == string(filepath.Separator) {
		return clean
	}
	return base
}

func findAllShortID(id string) string {
	id = strings.TrimSpace(id)
	runes := []rune(id)
	if len(runes) > 8 {
		return string(runes[:8])
	}
	if id == "" {
		return "—"
	}
	return id
}

func findAllTime(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Format("01-02 15:04")
}

// findAllOpen opens the hit's conversation, or reveals the matching text in
// the current root transcript. A transcript seq cannot be mapped to a feed
// block yet, so the current-session path is an honest text search, not a seq
// jump.
func (m *Model) findAllOpen(event overlay.Event) tea.Cmd {
	target, ok := event.Data.(findAllTarget)
	if !ok {
		return nil
	}
	m.popModal()
	team := strings.TrimSpace(target.TeamID)
	if team == "" {
		return nil
	}
	query := findAllJumpText(target.Snippet, target.Query)
	b1 := b1SearchFor(m)
	b1.query = query
	if team != m.currentTeam() {
		return m.open(team, "", "")
	}
	if target.SessionID == team {
		b1.b1Recompute(m)
		if len(b1.state.Matches) > 0 {
			b1.b1Install(m)
			b1.b1Reveal(m)
		}
		return nil
	}
	for _, view := range m.agents.list() {
		if view.Session != target.SessionID && view.ID != target.AgentID && view.Name != target.AgentLabel {
			continue
		}
		if view.Session == "" {
			break
		}
		if view.Name == "" {
			return m.notify("subagent transcript is not available", toastWarn)
		}
		return m.showAgent(view.Name)
	}
	return m.notify("subagent transcript is not live", toastWarn)
}

func findAllJumpText(snippet, fallback string) string {
	rest := snippet
	for {
		open := strings.Index(rest, store.SnippetOpen)
		if open < 0 {
			break
		}
		rest = rest[open+len(store.SnippetOpen):]
		close := strings.Index(rest, store.SnippetClose)
		if close < 0 {
			break
		}
		if text := strings.TrimSpace(textsafe.OneLine(rest[:close])); text != "" {
			return text
		}
		rest = rest[close+len(store.SnippetClose):]
	}
	return strings.TrimSpace(textsafe.OneLine(fallback))
}

func (f *findAllModal) Render(env overlay.Env) []string {
	width, height := max(env.Width, 1), max(env.Height, 1)
	t := b1Theme(env)
	lines := make([]string, 0, height)
	lines = append(lines, f.queryLine(t, width))
	if height <= 1 {
		return lines[:height]
	}
	lines = append(lines, f.filterLine(t, width))
	if height <= 2 {
		return lines[:height]
	}
	lines = append(lines, f.statusLine(t, width))
	if height <= len(lines) {
		return lines[:height]
	}
	slots := (height - len(lines)) / 2
	if slots <= 0 {
		return lines[:height]
	}
	if f.grouped {
		items := f.pageConversations()
		start := f.windowStart(len(items), slots)
		for i := start; i < len(items) && len(lines)+2 <= height; i++ {
			lines = append(lines, f.conversationLines(t, width, items[i], i == f.selected)...)
		}
		return lines
	}
	start := f.windowStart(len(f.hits), slots)
	for i := start; i < len(f.hits) && len(lines)+2 <= height; i++ {
		lines = append(lines, f.hitLines(t, width, f.hits[i], i == f.selected)...)
	}
	return lines
}

func (f *findAllModal) windowStart(count, slots int) int {
	if count <= slots {
		return 0
	}
	start := f.selected - slots/2
	start = clamp(start, 0, count-slots)
	return start
}

func (f *findAllModal) queryLine(t *theme.Theme, width int) string {
	prefix := "› "
	query := textsafe.Display(f.query)
	var text string
	if query == "" {
		text = t.Faint.Render("type to search all transcripts")
	} else {
		text = t.Text.Render(query)
	}
	return xansi.Truncate(t.Accent.Render(prefix)+text, width, "…")
}

func (f *findAllModal) filterLine(t *theme.Theme, width int) string {
	parts := make([]string, 0, 5)
	add := func(index int, label string) {
		style := t.Muted
		if f.focus == index {
			style = t.Warning
		}
		parts = append(parts, style.Render(label))
	}
	project := "all"
	if f.filters.currentProject {
		project = findAllProject(f.model.cwd())
		if project == "" {
			project = "current"
		}
	}
	add(findAllFocusProject, "project: "+project)
	if !f.grouped {
		add(findAllFocusAgent, "agent: "+textsafe.OneLine(f.agentLabel()))
		add(findAllFocusRole, "role: "+findAllRoleLabel(f.filters.role))
		session := "all"
		if f.filters.currentSession {
			session = "current"
		}
		add(findAllFocusSession, "session: "+session)
	}
	line := strings.Join(parts, t.Faint.Render(findAllDot))
	return xansi.Truncate(line, width, "…")
}

func findAllRoleLabel(role string) string {
	if role == "" {
		return "all"
	}
	return textsafe.OneLine(role)
}

func findAllCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (f *findAllModal) statusLine(t *theme.Theme, width int) string {
	var text string
	style := t.Muted
	switch {
	case f.err != nil:
		switch {
		case errors.Is(f.err, store.ErrSearchQueryEmpty):
			text, style = "add a term to search", t.Warning
		case errors.Is(f.err, store.ErrSearchQueryTooComplex):
			text, style = "query is too complex", t.Warning
		case errors.Is(f.err, store.ErrSearchQueryInvalid):
			text, style = "invalid search query", t.Warning
		default:
			text, style = "search failed: "+textsafe.OneLine(f.err.Error()), t.Error
		}
	case strings.TrimSpace(f.query) == "":
		text, style = "type to search messages and conversations", t.Faint
	case f.loading:
		text = "searching…"
	case f.searched && f.itemCount() == 0:
		text, style = "no matches", t.Warning
	case f.grouped:
		text = fmt.Sprintf("%s"+findAllDot+"page %d/%d", findAllCount(f.total, "conversation"), f.pageNumber(), f.pageCount())
	default:
		text = fmt.Sprintf("%s"+findAllDot+"page %d/%d", findAllCount(f.total, "hit"), f.pageNumber(), f.pageCount())
	}
	if f.truncated && f.err == nil {
		text += findAllDot + "recent " + compact(store.MaxRankedMatches)
	}
	if f.maxed && f.err == nil {
		text += findAllDot + "max " + compact(store.MaxSessionSearchLimit)
	}
	return xansi.Truncate(style.Render(text), width, "…")
}

func (f *findAllModal) hitLines(t *theme.Theme, width int, hit findAllHit, selected bool) []string {
	marker := "  "
	metaStyle, snippetStyle := t.Muted, t.Faint
	if selected {
		marker = "▸ "
		metaStyle, snippetStyle = t.Text, t.Muted
	}
	meta := findAllTime(hit.CreatedAt) + " " + findAllCell(hit.Project) + findAllDot +
		findAllCell(hit.SessionLabel) + findAllDot + findAllCell(hit.AgentLabel) + findAllDot +
		findAllCell(hit.Role) + findAllDot + fmt.Sprintf("#%d", hit.Rank)
	lines := make([]string, 0, 2)
	lines = append(lines, t.Warning.Render(marker)+metaStyle.Render(xansi.Truncate(meta, max(width-2, 1), "…")))
	snippet := findAllStyledSnippet(hit.Snippet, t)
	if snippet == "" {
		snippet = snippetStyle.Render("no preview")
	}
	lines = append(lines, "  "+snippetStyle.Render(xansi.Truncate(snippet, max(width-2, 1), "…")))
	return lines
}

func (f *findAllModal) conversationLines(t *theme.Theme, width int, hit findAllConversation, selected bool) []string {
	marker := "  "
	metaStyle, snippetStyle := t.Muted, t.Faint
	if selected {
		marker = "▸ "
		metaStyle, snippetStyle = t.Text, t.Muted
	}
	jump := findAllShortID(hit.BestSession)
	if jump == "—" {
		jump = findAllShortID(hit.TeamID)
	}
	meta := findAllTime(hit.UpdatedAt) + " " + findAllCell(hit.Project) + findAllDot +
		findAllCell(hit.Name) + findAllDot + fmt.Sprintf("%d hits", hit.Hits) + findAllDot +
		fmt.Sprintf("jump %s#%d", jump, hit.BestSeq)
	lines := make([]string, 0, 2)
	lines = append(lines, t.Warning.Render(marker)+metaStyle.Render(xansi.Truncate(meta, max(width-2, 1), "…")))
	snippet := findAllStyledSnippet(hit.Snippet, t)
	if snippet == "" {
		snippet = snippetStyle.Render("no preview")
	}
	lines = append(lines, "  "+snippetStyle.Render(xansi.Truncate(snippet, max(width-2, 1), "…")))
	return lines
}

func findAllCell(text string) string {
	text = textsafe.OneLine(text)
	if text == "" {
		return "—"
	}
	return text
}

// findAllStyledSnippet turns store highlight markers into the warning style.
// Markers are protected before textsafe.OneLine because it would drop the
// control characters they are made of.
func findAllStyledSnippet(snippet string, t *theme.Theme) string {
	const openMarker, closeMarker = "\uE000", "\uE001"
	const openRune, closeRune = '\uE000', '\uE001'
	protected := strings.NewReplacer(
		store.SnippetOpen, openMarker,
		store.SnippetClose, closeMarker,
	).Replace(snippet)
	plain := textsafe.OneLine(protected)
	if plain == "" {
		return ""
	}
	style := t.Warning.Bold(true)
	var out, segment strings.Builder
	highlighted := false
	flush := func() {
		if segment.Len() == 0 {
			return
		}
		if highlighted {
			out.WriteString(style.Render(segment.String()))
		} else {
			out.WriteString(segment.String())
		}
		segment.Reset()
	}
	for _, r := range plain {
		switch r {
		case openRune:
			flush()
			highlighted = true
		case closeRune:
			flush()
			highlighted = false
		default:
			segment.WriteRune(r)
		}
	}
	flush()
	return out.String()
}

func (f *findAllModal) Footer(env overlay.Env) string {
	_ = env
	switch {
	case f.err != nil:
		return "ctrl+r retry" + findAllDot + "esc close"
	case f.pageCount() > 1:
		return "↑↓ enter" + findAllDot + "[ ] pages" + findAllDot + "tab" + findAllDot + "ctrl+g" + findAllDot + "esc"
	case f.grouped:
		return "↑↓ enter" + findAllDot + "tab project" + findAllDot + "ctrl+g messages" + findAllDot + "esc"
	default:
		return "↑↓ enter" + findAllDot + "tab filters" + findAllDot + "ctrl+g group" + findAllDot + "esc"
	}
}

func (f *findAllModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	if f.focus != findAllFocusQuery {
		return overlay.Cursor{}, false
	}
	plain := []rune(textsafe.Display(f.query))
	caret := min(max(f.caret, 0), len(plain))
	x := findAllQueryWidth + xansi.StringWidth(string(plain[:caret]))
	x = min(max(x, 0), max(env.Width-1, 0))
	return overlay.Cursor{X: x, Y: 0, Shape: tea.CursorBar}, true
}
