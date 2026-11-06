package transcript

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	outputLines    = 24
	streamThrottle = 50 * time.Millisecond
	glyphOpen      = "▾"
	glyphClosed    = "▸"
	userBar        = "▍ "
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func Spinner(frame int) string { return spinner[frame%len(spinner)] }

type Context struct {
	Width    int
	Theme    *theme.Theme
	Markdown *markdown.Renderer
	Thinking bool
	Tools    bool
	Frame    int
	Now      time.Time
}

type Block interface {
	Render(c Context) []string
	Version() uint64
	// Animated blocks re-render every frame, for spinners and throttled streaming.
	Animated() bool
	// Compact blocks sit flush against neighbouring compact blocks.
	Compact() bool
}

type Toggler interface {
	Toggle(c Context)
}

type versioned struct{ version uint64 }

func (v *versioned) Version() uint64 { return v.version }
func (v *versioned) bump()           { v.version++ }

func wrap(text string, width int) []string {
	return strings.Split(xansi.Wrap(text, max(width, 1), ""), "\n")
}

func prefixed(lines []string, first, rest string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		out[i] = prefix + line
	}
	return out
}

func expanded(override *bool, global bool) bool {
	if override != nil {
		return *override
	}
	return global
}

func flip(override **bool, global bool) {
	next := !expanded(*override, global)
	*override = &next
}

type User struct {
	versioned
	Text    string
	Pending bool
}

func (b *User) Animated() bool { return false }
func (b *User) Compact() bool  { return false }

func (b *User) Render(c Context) []string {
	bar, text := c.Theme.Bar, c.Theme.Text
	if b.Pending {
		bar, text = c.Theme.Faint, c.Theme.Muted
	}
	lines := wrap(strings.TrimSpace(b.Text), c.Width-2)
	for i := range lines {
		lines[i] = bar.Render(userBar) + text.Render(lines[i])
	}
	return lines
}

type Prose struct {
	versioned
	Text      string
	Streaming bool

	rendered []string
	at       time.Time
	width    int
}

func (b *Prose) Animated() bool { return b.Streaming }
func (b *Prose) Compact() bool  { return false }

func (b *Prose) Append(delta string) {
	b.Text += delta
	b.bump()
}

func (b *Prose) Render(c Context) []string {
	if b.Streaming && b.width == c.Width && c.Now.Sub(b.at) < streamThrottle {
		return b.rendered
	}
	b.rendered, b.at, b.width = c.Markdown.Render(b.Text, c.Width), c.Now, c.Width
	return b.rendered
}

type Thinking struct {
	versioned
	Text      string
	Streaming bool
	Started   time.Time
	Took      time.Duration
	Open      *bool
}

func (b *Thinking) Animated() bool   { return b.Streaming }
func (b *Thinking) Compact() bool    { return true }
func (b *Thinking) Toggle(c Context) { flip(&b.Open, c.Thinking); b.bump() }

func (b *Thinking) Append(delta string) {
	b.Text += delta
	b.bump()
}

func (b *Thinking) Render(c Context) []string {
	open := expanded(b.Open, c.Thinking)
	glyph := c.Theme.Faint.Render(glyphClosed)
	if open {
		glyph = c.Theme.Faint.Render(glyphOpen)
	}
	if b.Streaming {
		glyph = c.Theme.Accent.Render(Spinner(c.Frame))
	}
	header := glyph + " " + c.Theme.Thinking.Render("thinking")
	if took := b.duration(c.Now); took >= time.Second {
		header += c.Theme.Faint.Render("  " + seconds(took))
	}
	if !open || strings.TrimSpace(b.Text) == "" {
		return []string{header}
	}
	body := wrap(strings.TrimSpace(b.Text), c.Width-2)
	for i := range body {
		body[i] = "  " + c.Theme.Thinking.Render(body[i])
	}
	return append([]string{header}, body...)
}

func (b *Thinking) duration(now time.Time) time.Duration {
	if b.Streaming && !b.Started.IsZero() {
		return now.Sub(b.Started)
	}
	return b.Took
}

func seconds(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

type Tool struct {
	versioned
	ID      string
	Name    string
	Label   string
	Output  string
	Summary string
	Failed  bool
	Running bool
	Started time.Time
	Open    *bool
}

func (b *Tool) Animated() bool   { return b.Running }
func (b *Tool) Compact() bool    { return true }
func (b *Tool) Toggle(c Context) { flip(&b.Open, c.Tools); b.bump() }

func (b *Tool) Finish(output, summary string, failed bool) {
	b.Output, b.Summary, b.Failed, b.Running = output, summary, failed, false
	b.bump()
}

func (b *Tool) Render(c Context) []string {
	t := c.Theme
	open := expanded(b.Open, c.Tools)
	glyph := t.Faint.Render(glyphClosed)
	switch {
	case b.Running:
		glyph = t.Accent.Render(Spinner(c.Frame))
	case b.Failed:
		glyph = t.Error.Render(glyphClosed)
	case open:
		glyph = t.Faint.Render(glyphOpen)
	}
	right := ""
	switch {
	case b.Running && !b.Started.IsZero() && c.Now.Sub(b.Started) >= time.Second:
		right = t.Faint.Render(seconds(c.Now.Sub(b.Started)))
	case b.Failed && b.Summary != "":
		right = t.Error.Render(b.Summary)
	case b.Summary != "":
		right = t.Faint.Render(b.Summary)
	}
	left := glyph + " " + t.Muted.Render(b.Name)
	if room := c.Width - lipgloss.Width(left) - lipgloss.Width(right) - 4; b.Label != "" && room > 0 {
		left += "  " + t.Faint.Render(xansi.Truncate(b.Label, room, "…"))
	}
	header := left
	if right != "" {
		header += strings.Repeat(" ", max(c.Width-lipgloss.Width(left)-lipgloss.Width(right), 1)) + right
	}
	if !open || strings.TrimSpace(b.Output) == "" {
		return []string{header}
	}
	return append([]string{header}, b.body(c)...)
}

func (b *Tool) body(c Context) []string {
	raw := strings.Split(strings.TrimRight(b.Output, "\n"), "\n")
	hidden := 0
	if len(raw) > outputLines {
		hidden, raw = len(raw)-outputLines, raw[:outputLines]
	}
	var out []string
	for _, line := range raw {
		style := c.Theme.Faint
		if b.Name == "edit" {
			style = diffStyle(c.Theme, line)
		}
		for _, wrapped := range wrap(strings.ReplaceAll(line, "\t", "    "), c.Width-2) {
			out = append(out, "  "+style.Render(wrapped))
		}
	}
	if hidden > 0 {
		out = append(out, "  "+c.Theme.Faint.Render(fmt.Sprintf("… %d more lines", hidden)))
	}
	return out
}

func diffStyle(t *theme.Theme, line string) lipgloss.Style {
	switch {
	case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"), strings.HasPrefix(line, "@@"):
		return t.Faint
	case strings.HasPrefix(line, "+"):
		return t.Success
	case strings.HasPrefix(line, "-"):
		return t.Error
	default:
		return t.Faint
	}
}

type Notice struct {
	versioned
	Sender string
	Text   string
	Quiet  bool
}

func (b *Notice) Animated() bool { return false }
func (b *Notice) Compact() bool  { return b.Quiet }

func (b *Notice) Render(c Context) []string {
	if b.Quiet {
		return prefixed(wrap(strings.TrimSpace(b.Text), c.Width-2), c.Theme.Faint.Render("○ "), "  ")
	}
	header := c.Theme.Agent.Render("◆ " + b.Sender)
	body := c.Markdown.Render(b.Text, c.Width-2)
	return append([]string{header}, prefixed(body, "  ", "  ")...)
}

type Failure struct {
	versioned
	Text string
}

func (b *Failure) Animated() bool { return false }
func (b *Failure) Compact() bool  { return false }

func (b *Failure) Render(c Context) []string {
	return prefixed(wrap(strings.TrimSpace(b.Text), c.Width-2), c.Theme.Error.Render("✗ "), "  ")
}

type Marker struct {
	versioned
	Text string
}

func (b *Marker) Animated() bool { return false }
func (b *Marker) Compact() bool  { return true }

func (b *Marker) Render(c Context) []string { return []string{c.Theme.Faint.Render(b.Text)} }
