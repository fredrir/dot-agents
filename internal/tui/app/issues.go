package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// IssueKind classifies a persistent failure or warning.
type IssueKind int

const (
	// IssueInfo is informational and normally short lived.
	IssueInfo IssueKind = iota
	// IssueWarn is a recoverable problem, such as invalid preferences.
	IssueWarn
	// IssueError is a broken connection or failed session.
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

// issue is a persistent message shown above the activity line until it is
// retried successfully or dismissed.
type issue struct {
	id          int
	kind        IssueKind
	text        string
	detail      string
	retry       func() tea.Cmd
	dismissible bool
}

// IssueView is a read-only copy of an issue for snapshots and feature code.
type IssueView struct {
	ID          int
	Kind        IssueKind
	Text        string
	Detail      string
	Retryable   bool
	Dismissible bool
}

// addIssue appends an issue, merging exact duplicates, and returns its id.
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

// AddIssue is the feature facing issue API. Phase B and C features use it for
// asynchronous failures; retry may be nil.
func (m *Model) AddIssue(kind IssueKind, text, detail string, dismissible bool, retry func() tea.Cmd) int {
	return m.addIssue(kind, text, detail, dismissible, retry)
}

// resolveIssue removes an issue because its cause is gone.
func (m *Model) resolveIssue(id int) {
	for i, existing := range m.issues {
		if existing.id == id {
			m.issues = append(m.issues[:i], m.issues[i+1:]...)
			return
		}
	}
}

// resolveIssueText removes issues with the given text, used when a retry
// succeeds.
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

// dismissIssue removes an issue because the user dismissed it.
func (m *Model) dismissIssue(id int) { m.resolveIssue(id) }

// DismissIssue dismisses an issue by id.
func (m *Model) DismissIssue(id int) { m.dismissIssue(id) }

// Issues returns a copy of the current issues for snapshots and tests.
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

// latestIssue finds the newest issue matching keep.
func (m *Model) latestIssue(keep func(*issue) bool) *issue {
	for i := len(m.issues) - 1; i >= 0; i-- {
		if keep(m.issues[i]) {
			return m.issues[i]
		}
	}
	return nil
}

// retryLatestIssue runs the newest retryable issue.
func (m *Model) retryLatestIssue() tea.Cmd {
	latest := m.latestIssue(func(existing *issue) bool { return existing.retry != nil })
	if latest == nil {
		return m.notify("nothing to retry", toastInfo)
	}
	return latest.retry()
}

// RetryLatestIssue retries the newest retryable issue.
func (m *Model) RetryLatestIssue() tea.Cmd { return m.retryLatestIssue() }

// dismissLatestIssue removes the newest dismissible issue.
func (m *Model) dismissLatestIssue() tea.Cmd {
	latest := m.latestIssue(func(existing *issue) bool { return existing.dismissible })
	if latest == nil {
		return m.notify("nothing to dismiss", toastInfo)
	}
	m.dismissIssue(latest.id)
	return nil
}

// visibleIssues returns the issues shown in the banner, newest first.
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

// clickIssue handles a click on the failure banner, returning true when the
// click was consumed by a banner row. The geometry comes from the current
// layout, not the last frame: once the last issue is dismissed the banner is
// gone, and a click on the row it used to cover belongs to the transcript.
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
	// Revalidate the id: the row list is written during render, so a dismissal
	// between the frame and the click could otherwise act on a stale issue.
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
