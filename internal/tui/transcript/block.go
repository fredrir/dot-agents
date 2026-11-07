package transcript

import (
	"fmt"
	"strings"
	"time"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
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

	// Compact selects the compact display mode: blocks drop their separating
	// gap lines and tool previews shrink to the compact size. State (running,
	// failed, interrupted) is never hidden by compact mode.
	Compact bool
	// Highlight, when set, wraps one rendered line of a block for transcript
	// search. The viewport applies it after rendering, to the rendered line
	// with its ANSI styling intact (callbacks strip for matching and splice
	// styles back in). block is the block being drawn and line is the
	// zero-based index of the line inside that block's Render result; gap
	// separator rows are not passed. The returned string replaces the line.
	Highlight func(block Block, line int, text string) string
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

// Attachment is a non-text piece of a user message. URL carries the actual
// image/file reference (an https URL or a data URL); it is for the app to use
// and is never printed in the transcript.
type Attachment struct {
	Name     string
	MIMEType string
	URL      string
	// Size is the decoded size in bytes when known (approximate for data URLs).
	Size    int64
	IsImage bool
}

type User struct {
	versioned
	Text        string
	Pending     bool
	Attachments []Attachment
}

func (b *User) Animated() bool { return false }
func (b *User) Compact() bool  { return false }

func (b *User) Render(c Context) []string {
	bar, text := c.Theme.Bar, c.Theme.Text
	if b.Pending {
		bar, text = c.Theme.Faint, c.Theme.Muted
	}
	width := max(c.Width-2, 1)
	var lines []string
	body := strings.TrimSpace(b.Text)
	// Keep the historical single bar line for an empty message with no
	// attachments; an attachment-only message renders just its chips.
	if body != "" || len(b.Attachments) == 0 {
		for _, line := range wrap(body, width) {
			lines = append(lines, bar.Render(userBar)+text.Render(line))
		}
	}
	return append(lines, b.attachmentLines(c, width)...)
}

// attachmentLines renders compact, dimmed chips after the message text.
// Image data URLs never reach the transcript: only the name is shown.
func (b *User) attachmentLines(c Context, width int) []string {
	bar := c.Theme.Bar
	if b.Pending {
		bar = c.Theme.Faint
	}
	var out []string
	for _, attachment := range b.Attachments {
		icon, name := "▤", strings.TrimSpace(attachment.Name)
		if attachment.IsImage {
			icon = "▧"
			if name == "" {
				name = "image"
			}
		}
		if name == "" {
			name = "attachment"
		}
		for i, line := range wrap(icon+" "+name, width) {
			prefix := bar.Render(userBar)
			if i > 0 {
				prefix = bar.Render("  ")
			}
			out = append(out, prefix+c.Theme.Faint.Render(line))
		}
	}
	return out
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
