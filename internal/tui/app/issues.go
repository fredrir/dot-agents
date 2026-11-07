package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

type IssueKind int

const (
	IssueInfo IssueKind = iota
	IssueWarn
	IssueError
)

func (k IssueKind) String() string {
	switch k {
	case IssueWarn:
		return "warn"
	case IssueError:
		return "error"
	default:
		return "info"
	}
}

type issue struct {
	id          int
	kind        IssueKind
	text        string
	detail      string
	retry       func() tea.Cmd
	dismissible bool
}

type IssueView struct {
	ID          int
	Kind        IssueKind
	Text        string
	Detail      string
	Retryable   bool
	Dismissible bool
}

func (m *Model) addIssue(kind IssueKind, text, detail string, dismissible bool, retry func() tea.Cmd) int {
	text = strings.TrimSpace(text)
	detail = strings.TrimSpace(detail)
	for _, existing := range m.issues {
		if existing.kind == kind && existing.text == text && existing.detail == detail {
			if existing.retry == nil && retry != nil {
				existing.retry = retry
			}
			return existing.id
		}
	}
	m.nextIssueID++
	id := m.nextIssueID
	m.issues = append(m.issues, &issue{
		id: id, kind: kind, text: text, detail: detail, retry: retry, dismissible: dismissible,
	})
	return id
}

func (m *Model) AddIssue(kind IssueKind, text, detail string, dismissible bool, retry func() tea.Cmd) int {
	return m.addIssue(kind, text, detail, dismissible, retry)
}

func (m *Model) resolveIssue(id int) {
	for i, existing := range m.issues {
		if existing.id == id {
			m.issues = append(m.issues[:i], m.issues[i+1:]...)
			return
		}
	}
}

func (m *Model) resolveIssueText(text string) {
	kept := m.issues[:0]
	for _, existing := range m.issues {
		if existing.text == text {
			continue
		}
		kept = append(kept, existing)
	}
	m.issues = kept
}

func (m *Model) dismissIssue(id int) { m.resolveIssue(id) }

func (m *Model) DismissIssue(id int) { m.dismissIssue(id) }

func (m *Model) Issues() []IssueView {
	views := make([]IssueView, 0, len(m.issues))
	for _, existing := range m.issues {
		views = append(views, IssueView{
			ID: existing.id, Kind: existing.kind, Text: existing.text, Detail: existing.detail,
			Retryable: existing.retry != nil, Dismissible: existing.dismissible,
		})
	}
	return views
}

func (m *Model) latestIssue(keep func(*issue) bool) *issue {
	for i := len(m.issues) - 1; i >= 0; i-- {
		if keep(m.issues[i]) {
			return m.issues[i]
		}
	}
	return nil
}

func (m *Model) retryLatestIssue() tea.Cmd {
	latest := m.latestIssue(func(existing *issue) bool { return existing.retry != nil })
	if latest == nil {
		return m.notify("nothing to retry", toastInfo)
	}
	return latest.retry()
}

func (m *Model) RetryLatestIssue() tea.Cmd { return m.retryLatestIssue() }

func (m *Model) dismissLatestIssue() tea.Cmd {
	latest := m.latestIssue(func(existing *issue) bool { return existing.dismissible })
	if latest == nil {
		return m.notify("nothing to dismiss", toastInfo)
	}
	m.dismissIssue(latest.id)
	return nil
}

func (m *Model) visibleIssues(limit int) []*issue {
	if limit <= 0 {
		return nil
	}
	visible := make([]*issue, 0, limit)
	for i := len(m.issues) - 1; i >= 0 && len(visible) < limit; i-- {
		visible = append(visible, m.issues[i])
	}
	return visible
}

func (m *Model) clickIssue(x, y int) (tea.Cmd, bool) {
	_ = x
	area := m.layout().Failures
	if area.Empty() || y < area.Min.Y || y >= area.Max.Y {
		return nil, false
	}
	m.failuresArea = area
	row := y - area.Min.Y
	if row < 0 || row >= len(m.failureRows) {
		return nil, true
	}
	id := m.failureRows[row]
	for _, existing := range m.issues {
		if existing.id != id {
			continue
		}
		if existing.retry != nil {
			return existing.retry(), true
		}
		if existing.dismissible {
			m.dismissIssue(id)
		}
		return nil, true
	}
	return nil, false
}
