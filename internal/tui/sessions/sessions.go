package sessions

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

const DefaultPageSize = 20

const (
	EventOpen   = "open"
	EventSearch = "search"
	EventFilter = "filter"
	EventPage   = "page"
	EventRetry  = "sessions-retry"
	EventRename = "rename"
)

type Item struct {
	ID        string
	Name      string
	Preview   string
	Project   string
	UpdatedAt time.Time
	Messages  int
}

type Project struct {
	Cwd           string
	Conversations int
}

type Query struct {
	Search  string
	Project string
	Offset  int
	Limit   int
}

type Options struct {
	Items    []Item
	Projects []Project
	Current  string
	PageSize int
	Total    int
	Loader   func(Query) tea.Cmd
	Renamer  func(id, name string) tea.Cmd
}

type Model struct {
	items    []Item
	projects []Project
	current  string
	pageSize int
	total    int
	loader   func(Query) tea.Cmd
	renamer  func(id, name string) tea.Cmd

	search         string
	searchDraft    string
	searching      bool
	projectFilter  string
	page           int
	selected       int
	offset         int
	loading        bool
	err            error
	renaming       bool
	renameText     []rune
	renameCursor   int
	renameID       string
	listTop        int
	lastListHeight int
	lastHeader     int
}

var _ overlay.Modal = (*Model)(nil)

func New(opts Options) *Model {
	m := &Model{
		current:  opts.Current,
		pageSize: opts.PageSize,
		total:    max(opts.Total, 0),
		loader:   opts.Loader,
		renamer:  opts.Renamer,
	}
	if m.pageSize <= 0 {
		m.pageSize = DefaultPageSize
	}
	m.SetProjects(opts.Projects)
	m.SetItems(opts.Items)
	return m
}

func (m *Model) Kind() overlay.Kind { return overlay.Center }

func (m *Model) Title() string { return "Sessions" }

func (m *Model) Current() string {
	if item, ok := m.Selected(); ok {
		return item.ID
	}
	return ""
}

func (m *Model) Selected() (Item, bool) {
	items := m.pageItems()
	if len(items) == 0 {
		return Item{}, false
	}
	index := min(max(m.selected, 0), len(items)-1)
	return items[index], true
}

func (m *Model) Items() []Item { return append([]Item(nil), m.items...) }

func (m *Model) Page() int { return m.page }

func (m *Model) Search() string { return m.search }

func (m *Model) Project() string { return m.projectFilter }

func (m *Model) Total() int { return m.totalCount() }

func (m *Model) Query() Query {
	return Query{
		Search:  m.search,
		Project: m.projectFilter,
		Offset:  m.page * m.pageSize,
		Limit:   m.pageSize,
	}
}

func (m *Model) SetItems(items []Item) {
	previous := ""
	if item, ok := m.Selected(); ok {
		previous = item.ID
	}
	m.items = append([]Item(nil), items...)
	sortItems(m.items)
	m.loading = false
	m.err = nil

	index := 0
	if previous != "" {
		for i, item := range m.pageItems() {
			if item.ID == previous {
				index = i
				break
			}
		}
	}
	m.selected = min(index, max(len(m.pageItems())-1, 0))
	if m.selected < 0 {
		m.selected = 0
	}
}

func (m *Model) SetProjects(projects []Project) {
	m.projects = append([]Project(nil), projects...)
	sortProjects(m.projects)
	if m.projectFilter != "" && !m.hasProject(m.projectFilter) {
		m.projectFilter = ""
		m.page, m.selected, m.offset = 0, 0, 0
	}
}

func (m *Model) SetTotal(total int) {
	m.total = max(total, 0)
	if m.page >= m.pageCount() {
		m.page = m.pageCount() - 1
		m.selected, m.offset = 0, 0
	}
}

func (m *Model) SetLoading(loading bool) {
	m.loading = loading
	if loading {
		m.err = nil
	}
}

func (m *Model) SetError(err error) {
	m.err = err
	if err != nil {
		m.loading = false
	}
}

func (m *Model) Load() tea.Cmd {
	if m.loader == nil {
		return nil
	}
	m.loading = true
	m.err = nil
	return m.loader(m.Query())
}

func (m *Model) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		switch {
		case m.renaming:
			m.insertRename(msg.Content)
		case m.searching:
			m.searchDraft += msg.Content
		}
		return overlay.Event{}, nil, true
	case tea.PasteStartMsg, tea.PasteEndMsg:
		return overlay.Event{}, nil, true
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.move(-3)
			return overlay.Event{}, nil, true
		case tea.MouseWheelDown:
			m.move(3)
			return overlay.Event{}, nil, true
		default:
			return overlay.Event{}, nil, false
		}
	case tea.MouseClickMsg:
		return m.handleClick(msg)
	}
	return overlay.Event{}, nil, false
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	if m.renaming {
		return m.handleRenameKey(msg)
	}
	if m.searching {
		return m.handleSearchKey(msg)
	}
	switch msg.String() {
	case "esc", "q":
		return overlay.Close(), nil, true
	case "/":
		m.searching = true
		m.searchDraft = m.search
		m.page, m.selected, m.offset = 0, 0, 0
		return overlay.Event{}, nil, true
	case "enter":
		if item, ok := m.Selected(); ok {
			return overlay.Event{Kind: EventOpen, Value: item.ID}, nil, true
		}
		return overlay.Event{}, nil, true
	case "r":
		m.startRename()
		return overlay.Event{}, nil, true
	case "j", "down":
		m.move(1)
		return overlay.Event{}, nil, true
	case "k", "up":
		m.move(-1)
		return overlay.Event{}, nil, true
	case "home", "g":
		m.jump(0)
		return overlay.Event{}, nil, true
	case "end", "G":
		m.jump(len(m.pageItems()) - 1)
		return overlay.Event{}, nil, true
	case "]", "pgdown":
		return m.goPage(m.page + 1)
	case "[", "pgup":
		return m.goPage(m.page - 1)
	case "right", "ctrl+p":
		return m.cycleProject(1)
	case "left", "ctrl+n":
		return m.cycleProject(-1)
	case "ctrl+r":
		return overlay.Event{Kind: EventRetry}, m.Load(), true
	}
	return overlay.Event{}, nil, false
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	switch msg.String() {
	case "esc":
		m.searching = false
		m.searchDraft = m.search
		return overlay.Event{}, nil, true
	case "enter":
		m.search = strings.TrimSpace(m.searchDraft)
		m.searchDraft = m.search
		m.searching = false
		m.page, m.selected, m.offset = 0, 0, 0
		var cmd tea.Cmd
		if m.loader != nil {
			m.loading = true
			m.err = nil
			cmd = m.loader(m.Query())
		}
		return overlay.Event{Kind: EventSearch, Value: m.search}, cmd, true
	case "ctrl+u":
		m.searchDraft = ""
		return overlay.Event{}, nil, true
	case "backspace":
		if runes := []rune(m.searchDraft); len(runes) > 0 {
			m.searchDraft = string(runes[:len(runes)-1])
		}
		return overlay.Event{}, nil, true
	}
	if isTextKey(msg) {
		m.searchDraft += msg.Text
		return overlay.Event{}, nil, true
	}
	if msg.Mod&tea.ModCtrl != 0 {
		return overlay.Event{}, nil, false
	}
	return overlay.Event{}, nil, true
}

func (m *Model) handleRenameKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	switch msg.String() {
	case "esc":
		m.renaming = false
		m.renameText, m.renameCursor, m.renameID = nil, 0, ""
		return overlay.Event{}, nil, true
	case "enter":
		return m.commitRename()
	case "left":
		m.renameCursor = max(m.renameCursor-1, 0)
		return overlay.Event{}, nil, true
	case "right":
		m.renameCursor = min(m.renameCursor+1, len(m.renameText))
		return overlay.Event{}, nil, true
	case "home":
		m.renameCursor = 0
		return overlay.Event{}, nil, true
	case "end":
		m.renameCursor = len(m.renameText)
		return overlay.Event{}, nil, true
	case "ctrl+u":
		m.renameText, m.renameCursor = nil, 0
		return overlay.Event{}, nil, true
	case "backspace":
		if m.renameCursor > 0 {
			m.renameText = append(m.renameText[:m.renameCursor-1], m.renameText[m.renameCursor:]...)
			m.renameCursor--
		}
		return overlay.Event{}, nil, true
	case "delete":
		if m.renameCursor < len(m.renameText) {
			m.renameText = append(m.renameText[:m.renameCursor], m.renameText[m.renameCursor+1:]...)
		}
		return overlay.Event{}, nil, true
	}
	if isTextKey(msg) {
		m.insertRename(msg.Text)
		return overlay.Event{}, nil, true
	}
	if msg.Mod&tea.ModCtrl != 0 {
		return overlay.Event{}, nil, false
	}
	return overlay.Event{}, nil, true
}

func (m *Model) startRename() {
	item, ok := m.Selected()
	if !ok {
		return
	}
	m.renaming = true
	m.renameID = item.ID
	m.renameText = []rune(item.Name)
	m.renameCursor = len(m.renameText)
}

func (m *Model) insertRename(text string) {
	if text == "" {
		return
	}
	runes := []rune(text)
	next := make([]rune, 0, len(m.renameText)+len(runes))
	next = append(next, m.renameText[:m.renameCursor]...)
	next = append(next, runes...)
	next = append(next, m.renameText[m.renameCursor:]...)
	m.renameText = next
	m.renameCursor += len(runes)
}

func (m *Model) commitRename() (overlay.Event, tea.Cmd, bool) {
	id := m.renameID
	name := strings.TrimSpace(string(m.renameText))
	m.renaming = false
	m.renameText, m.renameCursor, m.renameID = nil, 0, ""
	if id == "" {
		return overlay.Event{}, nil, true
	}
	for i := range m.items {
		if m.items[i].ID == id {
			m.items[i].Name = name
			break
		}
	}
	event := overlay.Event{Kind: EventRename, Value: id, Data: name}
	if m.renamer == nil {
		return event, nil, true
	}
	return event, m.renamer(id, name), true
}

func (m *Model) handleClick(msg tea.MouseClickMsg) (overlay.Event, tea.Cmd, bool) {
	if msg.Button != tea.MouseNone && msg.Button != tea.MouseLeft {
		return overlay.Event{}, nil, false
	}
	row := msg.Y - m.lastHeader - m.listTop
	if row < 0 || row >= m.lastListHeight {
		return overlay.Event{}, nil, false
	}
	index := m.offset + row
	if index < 0 || index >= len(m.pageItems()) {
		return overlay.Event{}, nil, false
	}
	m.selected = index
	return overlay.Event{}, nil, true
}

func (m *Model) move(delta int) {
	items := m.pageItems()
	if len(items) == 0 {
		m.selected = 0
		return
	}
	m.selected = ((m.selected+delta)%len(items) + len(items)) % len(items)
}

func (m *Model) jump(index int) {
	items := m.pageItems()
	if len(items) == 0 {
		m.selected = 0
		return
	}
	m.selected = min(max(index, 0), len(items)-1)
}

func (m *Model) goPage(page int) (overlay.Event, tea.Cmd, bool) {
	page = min(max(page, 0), m.pageCount()-1)
	if page == m.page {
		return overlay.Event{}, nil, true
	}
	m.page = page
	m.selected, m.offset = 0, 0
	var cmd tea.Cmd
	if m.loader != nil {
		m.loading = true
		m.err = nil
		cmd = m.loader(m.Query())
	}
	return overlay.Event{Kind: EventPage, Index: page}, cmd, true
}

func (m *Model) cycleProject(delta int) (overlay.Event, tea.Cmd, bool) {
	choices := append([]string{""}, m.projectChoices()...)
	index := 0
	for i, cwd := range choices {
		if cwd == m.projectFilter {
			index = i
			break
		}
	}
	next := ((index+delta)%len(choices) + len(choices)) % len(choices)
	if choices[next] == m.projectFilter {
		return overlay.Event{}, nil, true
	}
	m.projectFilter = choices[next]
	m.page, m.selected, m.offset = 0, 0, 0
	var cmd tea.Cmd
	if m.loader != nil {
		m.loading = true
		m.err = nil
		cmd = m.loader(m.Query())
	}
	return overlay.Event{Kind: EventFilter, Value: m.projectFilter}, cmd, true
}

func (m *Model) projectChoices() []string {
	seen := make(map[string]bool, len(m.projects))
	out := make([]string, 0, len(m.projects))
	for _, project := range m.projects {
		if project.Cwd == "" || seen[project.Cwd] {
			continue
		}
		seen[project.Cwd] = true
		out = append(out, project.Cwd)
	}
	return out
}

func (m *Model) hasProject(cwd string) bool {
	for _, project := range m.projects {
		if project.Cwd == cwd {
			return true
		}
	}
	return false
}

func (m *Model) activeSearch() string {
	if m.searching {
		return strings.TrimSpace(m.searchDraft)
	}
	return m.search
}

func (m *Model) filtered() []Item {
	query := strings.ToLower(m.activeSearch())
	out := make([]Item, 0, len(m.items))
	for _, item := range m.items {
		if m.projectFilter != "" && item.Project != m.projectFilter {
			continue
		}
		if !matches(item, query) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (m *Model) pageItems() []Item {
	items := m.filtered()
	if m.serverPaged() {
		if len(items) > m.pageSize {
			return items[:m.pageSize]
		}
		return items
	}
	start := min(m.page*m.pageSize, len(items))
	end := min(start+m.pageSize, len(items))
	return items[start:end]
}

func (m *Model) serverPaged() bool {
	return m.loader != nil || m.total > len(m.items)
}

func (m *Model) totalCount() int {
	if m.serverPaged() {
		if m.total > 0 {
			return m.total
		}
		return len(m.pageItems())
	}
	if m.activeSearch() != "" || m.projectFilter != "" {
		return len(m.filtered())
	}
	if m.total > 0 {
		return m.total
	}
	return len(m.items)
}

func (m *Model) pageCount() int {
	total := m.totalCount()
	if total <= 0 {
		return 1
	}
	return max(1, (total+m.pageSize-1)/m.pageSize)
}

func isTextKey(msg tea.KeyPressMsg) bool {
	return msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) == 0
}
