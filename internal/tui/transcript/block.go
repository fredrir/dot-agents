package transcript

import (
	"fmt"
	"strings"
	"time"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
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
	// Accessible selects the linear screen-reader presentation: explicit role
	// labels instead of bars/glyphs and static text instead of spinners.
	Accessible bool
}

type Block interface {
	Render(c Context) []string
	Version() uint64
	// Animated blocks re-render every frame, for spinners and throttled streaming.
	Animated() bool
	// Compact blocks sit flush against neighbouring compact blocks.
	Compact() bool
}

// plainTheme backs a zero-value Context. Its zero lipgloss styles render
// unstyled text, so blocks stay width-safe without a caller-supplied theme.
var plainTheme = &theme.Theme{}

// themeOrDefault returns the context theme, substituting a plain one for a
// zero-value Context so Render never dereferences a nil theme.
func (c Context) themeOrDefault() *theme.Theme {
	if c.Theme != nil {
		return c.Theme
	}
	return plainTheme
}

// renderMarkdown renders committed Markdown, falling back to plain wrapping
// when the caller supplied no renderer (a zero-value Context).
func (c Context) renderMarkdown(text string, width int) []string {
	if c.Markdown == nil {
		return wrap(text, width)
	}
	return c.Markdown.Render(text, width)
}

// renderStreamingMarkdown is renderMarkdown for a still-growing message.
func (c Context) renderStreamingMarkdown(text string, width int) []string {
	if c.Markdown == nil {
		return wrap(text, width)
	}
	return c.Markdown.RenderStreaming(text, width)
}

type Toggler interface {
	Toggle(c Context)
}

type versioned struct{ version uint64 }

func (v *versioned) Version() uint64 { return v.version }
func (v *versioned) bump()           { v.version++ }

// sanitizeText removes terminal escape sequences from multi-line text while
// preserving every newline. textsafe.Sanitize consumes a malformed string
// sequence to the end of its input, so a truncated OSC/DCS in one line would
// otherwise swallow the following lines; sanitizing line by line keeps the
// line count stable, and the introducer is gone before the next line.
func sanitizeText(text string) string { return sanitizeLinesWith(text, textsafe.Sanitize) }

// sanitizeDisplayText is sanitizeText for human-facing text: it also drops
// dangerous Unicode format controls (bidi overrides, zero-width spaces).
func sanitizeDisplayText(text string) string { return sanitizeLinesWith(text, textsafe.Display) }

func sanitizeLinesWith(text string, clean func(string) string) string {
	if clean(text) == text {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for len(text) > 0 {
		line := text
		newline := false
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			line, text, newline = text[:i], text[i+1:], true
		} else {
			text = ""
		}
		b.WriteString(clean(line))
		if newline {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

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
	t := c.themeOrDefault()
	bar, text := t.Bar, t.Text
	if b.Pending {
		bar, text = t.Faint, t.Muted
	}
	var lines []string
	body := strings.TrimSpace(sanitizeDisplayText(b.Text))
	if c.Accessible {
		const label = "You: "
		width := max(c.Width-len(label), 1)
		wrapped := wrap(body, width)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		for i, line := range wrapped {
			prefix := strings.Repeat(" ", len(label))
			if i == 0 {
				prefix = t.Accent.Bold(true).Render(label)
			}
			lines = append(lines, prefix+text.Render(line))
		}
		return append(lines, b.attachmentLines(c, width)...)
	}
	width := max(c.Width-2, 1)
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
	t := c.themeOrDefault()
	bar := t.Bar
	if b.Pending {
		bar = t.Faint
	}
	var out []string
	for _, attachment := range b.Attachments {
		icon, name := "▤", textsafe.OneLine(attachment.Name)
		if c.Accessible {
			icon = "Attachment:"
		}
		if attachment.IsImage {
			icon = "▧"
			if c.Accessible {
				icon = "Image:"
			}
			if name == "" {
				name = "image"
			}
		}
		if name == "" {
			name = "attachment"
		}
		for i, line := range wrap(icon+" "+name, width) {
			prefix := bar.Render(userBar)
			if c.Accessible {
				prefix = strings.Repeat(" ", len("You: "))
			}
			if i > 0 {
				prefix = strings.Repeat(" ", xansi.StringWidth(prefix))
			}
			out = append(out, prefix+t.Faint.Render(line))
		}
	}
	return out
}

type Prose struct {
	versioned
	Text      string
	Streaming bool

	rendered           []string
	at                 time.Time
	width              int
	renderedVersion    uint64
	renderedStreaming  bool
	renderedSet        bool
	renderedAccessible bool
	markdown           *markdown.Renderer
}

func (b *Prose) Animated() bool { return b.Streaming }
func (b *Prose) Compact() bool  { return false }

func (b *Prose) Append(delta string) {
	b.Text += delta
	b.bump()
}

func (b *Prose) Render(c Context) []string {
	// No new delta and no width change: reuse the last render even when the
	// throttle window has elapsed. The viewport asks animated blocks to draw
	// every frame, but prose only changes when a delta arrives.
	if b.renderedSet && b.markdown == c.Markdown && b.width == c.Width &&
		b.renderedVersion == b.version && b.renderedStreaming == b.Streaming &&
		b.renderedAccessible == c.Accessible {
		return b.rendered
	}
	if b.Streaming && b.renderedSet && b.width == c.Width && c.Now.Sub(b.at) < streamThrottle {
		return b.rendered
	}
	// Source text is model-controlled: strip terminal escapes (and Unicode
	// format controls) before Markdown sees it. Sanitizing happens only on a
	// cache miss, so repeated frames and resizes stay cheap.
	text := sanitizeDisplayText(b.Text)
	renderWidth := c.Width
	if c.Accessible {
		renderWidth = max(c.Width-len("Assistant: "), 1)
	}
	var lines []string
	if b.Streaming {
		// Growing messages use the fast path; the committed render below is
		// what gives the final message complete glamour formatting.
		lines = c.renderStreamingMarkdown(text, renderWidth)
	} else {
		lines = c.renderMarkdown(text, renderWidth)
	}
	if c.Accessible {
		label := c.themeOrDefault().Accent.Bold(true).Render("Assistant: ")
		if len(lines) == 0 {
			lines = []string{label}
		} else {
			lines[0] = label + lines[0]
		}
	}
	b.rendered, b.at, b.width = lines, c.Now, c.Width
	b.renderedVersion, b.renderedStreaming, b.renderedSet = b.version, b.Streaming, true
	b.renderedAccessible = c.Accessible
	b.markdown = c.Markdown
	return b.rendered
}

type Thinking struct {
	versioned
	Text      string
	Streaming bool
	Started   time.Time
	Took      time.Duration
	Open      *bool

	// cleanText caches the sanitized body for the current version so an
	// animated thinking block does not rescan the whole text every frame.
	cleanText    string
	cleanVersion uint64
	cleanLen     int
	cleanSet     bool
}

func (b *Thinking) Animated() bool   { return b.Streaming }
func (b *Thinking) Compact() bool    { return true }
func (b *Thinking) Toggle(c Context) { flip(&b.Open, c.Thinking); b.bump() }

func (b *Thinking) Append(delta string) {
	b.Text += delta
	b.bump()
}

func (b *Thinking) Render(c Context) []string {
	t := c.themeOrDefault()
	open := expanded(b.Open, c.Thinking)
	if c.Accessible {
		header := t.Thinking.Render("Thinking: ")
		if b.Streaming {
			header += t.Accent.Render("…")
		}
		if took := b.duration(c.Now); took >= time.Second {
			header += t.Faint.Render("  " + seconds(took))
		}
		text := b.sanitizedText()
		if !open || strings.TrimSpace(text) == "" {
			return []string{header}
		}
		body := wrap(strings.TrimSpace(text), c.Width-2)
		for i := range body {
			body[i] = "  " + t.Thinking.Render(body[i])
		}
		return append([]string{header}, body...)
	}
	glyph := t.Faint.Render(glyphClosed)
	if open {
		glyph = t.Faint.Render(glyphOpen)
	}
	if b.Streaming {
		glyph = t.Accent.Render(Spinner(c.Frame))
	}
	header := glyph + " " + t.Thinking.Render("thinking")
	if took := b.duration(c.Now); took >= time.Second {
		header += t.Faint.Render("  " + seconds(took))
	}
	text := b.sanitizedText()
	if !open || strings.TrimSpace(text) == "" {
		return []string{header}
	}
	body := wrap(strings.TrimSpace(text), c.Width-2)
	for i := range body {
		body[i] = "  " + t.Thinking.Render(body[i])
	}
	return append([]string{header}, body...)
}

// sanitizedText returns the thinking body without terminal escape sequences.
// The cache is keyed by version, so streaming frames reuse one sanitize pass
// per delta while the text keeps growing.
func (b *Thinking) sanitizedText() string {
	if b.cleanSet && b.cleanVersion == b.Version() && b.cleanLen == len(b.Text) {
		return b.cleanText
	}
	b.cleanText = sanitizeDisplayText(b.Text)
	b.cleanVersion, b.cleanLen, b.cleanSet = b.Version(), len(b.Text), true
	return b.cleanText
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
	t := c.themeOrDefault()
	text := sanitizeDisplayText(b.Text)
	if b.Quiet {
		prefix := t.Faint.Render("○ ")
		if c.Accessible {
			prefix = t.Faint.Render("Notice: ")
		}
		return prefixed(wrap(strings.TrimSpace(text), c.Width-2), prefix, "  ")
	}
	header := t.Agent.Render("◆ " + textsafe.OneLine(b.Sender))
	if c.Accessible {
		header = t.Agent.Render("Notice: " + textsafe.OneLine(b.Sender))
	}
	body := c.renderMarkdown(text, c.Width-2)
	return append([]string{header}, prefixed(body, "  ", "  ")...)
}

type Failure struct {
	versioned
	Text string
}

func (b *Failure) Animated() bool { return false }
func (b *Failure) Compact() bool  { return false }

func (b *Failure) Render(c Context) []string {
	t := c.themeOrDefault()
	prefix := t.Error.Render("✗ ")
	width := max(c.Width-2, 1)
	if c.Accessible {
		prefix = t.Error.Render("Error: ")
		width = max(c.Width-len("Error: "), 1)
	}
	return prefixed(wrap(strings.TrimSpace(sanitizeDisplayText(b.Text)), width), prefix, strings.Repeat(" ", xansi.StringWidth(prefix)))
}

type Marker struct {
	versioned
	Text string
}

func (b *Marker) Animated() bool { return false }
func (b *Marker) Compact() bool  { return true }

func (b *Marker) Render(c Context) []string {
	return []string{c.themeOrDefault().Faint.Render(textsafe.OneLine(sanitizeDisplayText(b.Text)))}
}
