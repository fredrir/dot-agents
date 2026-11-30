package onboarding

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type rowKind int

const (
	rowItem rowKind = iota
	rowHeader
	rowNote
)

type row struct {
	kind    rowKind
	title   string
	tag     string
	search  string
	checked bool
	id      string
}

type checklist struct {
	rows   []row
	filter field
	shown  []int
	cursor int
	offset int
	multi  bool
}

func (c *checklist) setRows(rows []row) {
	c.rows = rows
	c.refilter()
}

func (c *checklist) refilter() {
	query := strings.Fields(strings.ToLower(c.filter.text()))
	c.shown = c.shown[:0]
	header := -1
	headerShown := false
	for i, r := range c.rows {
		switch r.kind {
		case rowHeader:
			header, headerShown = i, false
			continue
		case rowNote:
			if len(query) > 0 {
				continue
			}
		case rowItem:
			if !matches(r.search+" "+strings.ToLower(r.title), query) {
				continue
			}
		}
		if header >= 0 && !headerShown {
			c.shown = append(c.shown, header)
			headerShown = true
		}
		c.shown = append(c.shown, i)
	}
	c.cursor = 0
	c.offset = 0
	c.settle(1)
}

func matches(haystack string, query []string) bool {
	for _, token := range query {
		if !strings.Contains(haystack, token) {
			return false
		}
	}
	return true
}

func (c *checklist) selectable(i int) bool {
	return i >= 0 && i < len(c.shown) && c.rows[c.shown[i]].kind == rowItem
}

func (c *checklist) settle(direction int) {
	for i := c.cursor; i >= 0 && i < len(c.shown); i += direction {
		if c.selectable(i) {
			c.cursor = i
			return
		}
	}
	for i := c.cursor; i >= 0 && i < len(c.shown); i -= direction {
		if c.selectable(i) {
			c.cursor = i
			return
		}
	}
}

func (c *checklist) move(delta int) {
	if len(c.shown) == 0 {
		return
	}
	direction := 1
	if delta < 0 {
		direction = -1
	}
	target := max(0, min(c.cursor+delta, len(c.shown)-1))
	for i := target; i >= 0 && i < len(c.shown); i += direction {
		if c.selectable(i) {
			c.cursor = i
			return
		}
	}
}

func (c *checklist) focusID(id string) {
	for i, index := range c.shown {
		if c.rows[index].kind == rowItem && c.rows[index].id == id {
			c.cursor = i
			return
		}
	}
}

func (c *checklist) current() (*row, bool) {
	if !c.selectable(c.cursor) {
		return nil, false
	}
	return &c.rows[c.shown[c.cursor]], true
}

func (c *checklist) toggle() {
	if r, ok := c.current(); ok {
		r.checked = !r.checked
	}
}

func (c *checklist) anyChecked() bool {
	for _, r := range c.rows {
		if r.kind == rowItem && r.checked {
			return true
		}
	}
	return false
}

// pick resolves enter: a filtered or empty selection takes the highlighted row.
func (c *checklist) pick() {
	r, ok := c.current()
	if !ok {
		return
	}
	if !c.multi {
		for i := range c.rows {
			c.rows[i].checked = false
		}
		r.checked = true
		return
	}
	if c.filter.text() != "" || !c.anyChecked() {
		r.checked = true
	}
}

func (c *checklist) key(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "up", "ctrl+p":
		c.move(-1)
	case "down", "ctrl+n":
		c.move(1)
	case "pgup":
		c.move(-10)
	case "pgdown":
		c.move(10)
	case "space", " ":
		if !c.multi {
			return
		}
		c.toggle()
		if c.filter.text() != "" {
			id := ""
			if r, ok := c.current(); ok {
				id = r.id
			}
			c.filter.set("")
			c.refilter()
			c.focusID(id)
		}
	default:
		before := c.filter.text()
		if c.filter.edit(msg) && c.filter.text() != before {
			c.refilter()
		}
	}
}

func (c *checklist) paste(text string) {
	c.filter.insert(strings.ReplaceAll(singleLine(text), " ", ""))
	c.refilter()
}

func (c *checklist) render(t *theme.Theme, width, height int) []string {
	if height <= 0 {
		return nil
	}
	if c.cursor < c.offset {
		c.offset = c.cursor
	}
	if c.cursor >= c.offset+height {
		c.offset = c.cursor - height + 1
	}
	if c.offset > 0 && c.rows[c.shown[c.offset-1]].kind == rowHeader && c.cursor < c.offset+height-1 {
		c.offset--
	}
	c.offset = max(0, min(c.offset, max(len(c.shown)-height, 0)))
	out := make([]string, 0, height)
	end := min(len(c.shown), c.offset+height)
	for i := c.offset; i < end; i++ {
		out = append(out, c.line(t, c.rows[c.shown[i]], i == c.cursor, width))
	}
	if hidden := len(c.shown) - end; hidden > 0 && len(out) > 0 {
		out[len(out)-1] = t.Faint.Render(fmt.Sprintf("  … %d more", hidden+1))
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

func (c *checklist) line(t *theme.Theme, r row, active bool, width int) string {
	switch r.kind {
	case rowHeader:
		return clip(t.Muted.Bold(true).Render(r.title), width)
	case rowNote:
		return clip(t.Error.Render("  "+r.title), width)
	case rowItem:
	}
	marker, style := "  ", t.Text
	if active {
		marker, style = "› ", t.Accent
	}
	box := ""
	if c.multi {
		box = "[ ] "
		if r.checked {
			box = "[x] "
		}
	}
	left := marker + box + r.title
	tag := ""
	if r.tag != "" {
		tag = " " + r.tag
	}
	room := width - lipgloss.Width(tag)
	if lipgloss.Width(left) > room {
		left = xansi.Truncate(left, max(room, 1), "…")
	}
	gap := strings.Repeat(" ", max(width-lipgloss.Width(left)-lipgloss.Width(tag), 0))
	return clip(style.Render(left)+gap+t.Faint.Render(tag), width)
}

func clip(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(line) <= width {
		return line
	}
	return xansi.Truncate(line, width, "…")
}
