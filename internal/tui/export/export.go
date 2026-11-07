// Package export serialises transcript blocks into portable documents.
//
// Three formats are supported: Markdown, plain text and a standalone HTML
// document. Markdown and HTML use the blocks' source text (never the ANSI
// rendered form) so the result is useful outside the terminal. Plain text is
// built from the same source fields, wrapped to Options.Width, and omits the
// viewport's interactive affordances (user bar, tool previews, expand hints).
package export

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// Format selects the serialisation format.
type Format int

const (
	Markdown Format = iota
	Text
	HTML
)

func (f Format) String() string {
	switch f {
	case Markdown:
		return "markdown"
	case Text:
		return "text"
	case HTML:
		return "html"
	default:
		return fmt.Sprintf("Format(%d)", int(f))
	}
}

// ParseFormat parses a user supplied format name. It accepts md, markdown, txt,
// text, html and htm, case-insensitively and with an optional leading dot.
func ParseFormat(s string) (Format, error) {
	name := strings.ToLower(strings.TrimSpace(s))
	name = strings.TrimPrefix(name, ".")
	switch name {
	case "md", "markdown":
		return Markdown, nil
	case "txt", "text":
		return Text, nil
	case "html", "htm":
		return HTML, nil
	default:
		return Markdown, fmt.Errorf("export: unsupported format %q", s)
	}
}

// Options controls an export.
//
// Format is the format written by Write and String; its zero value is
// Markdown. Cwd and Now are optional header metadata (Now defaults to
// time.Now). Title defaults to "Transcript". Width only affects plain-text
// rendering and the rendered fallback for unknown blocks; plain-text lines are
// wrapped to it. It defaults to the context width or 80.
type Options struct {
	Title           string
	Width           int
	IncludeThinking bool
	IncludeTools    bool
	Theme           *theme.Theme

	// Format selects the output format. The zero value is Markdown.
	Format Format
	// Cwd is shown in the exported document header when non-empty.
	Cwd string
	// Now is the export timestamp. The zero value means time.Now().
	Now time.Time
}

// String serialises blocks to a string using opts.Format.
func String(blocks []transcript.Block, ctx transcript.Context, opts Options) (string, error) {
	return render(blocks, ctx, opts)
}

// Write serialises blocks to w using opts.Format.
func Write(w io.Writer, blocks []transcript.Block, ctx transcript.Context, opts Options) error {
	if w == nil {
		return errors.New("export: nil writer")
	}
	out, err := render(blocks, ctx, opts)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, out)
	return err
}

// Export is a convenience wrapper that selects format explicitly. It is
// equivalent to setting opts.Format and calling Write.
func Export(w io.Writer, format Format, blocks []transcript.Block, ctx transcript.Context, opts Options) error {
	opts.Format = format
	return Write(w, blocks, ctx, opts)
}

func render(blocks []transcript.Block, ctx transcript.Context, opts Options) (string, error) {
	env := newEnv(ctx, opts)
	switch opts.Format {
	case Markdown:
		return renderMarkdown(blocks, env), nil
	case Text:
		return renderText(blocks, env), nil
	case HTML:
		return renderHTML(blocks, env), nil
	default:
		return "", fmt.Errorf("export: unsupported format %d", int(opts.Format))
	}
}

type env struct {
	opts  Options
	ctx   transcript.Context
	theme *theme.Theme
	width int
}

func newEnv(ctx transcript.Context, opts Options) env {
	t := opts.Theme
	if t == nil {
		t = ctx.Theme
	}
	if t == nil {
		t = theme.New(true)
	}
	width := opts.Width
	if width <= 0 {
		width = ctx.Width
	}
	if width <= 0 {
		width = 80
	}
	if width < 10 {
		width = 10
	}
	ctx.Theme = t
	ctx.Width = width
	ctx.Thinking = opts.IncludeThinking
	ctx.Tools = opts.IncludeTools
	if ctx.Markdown == nil {
		ctx.Markdown = markdown.New(t)
	}
	return env{opts: opts, ctx: ctx, theme: t, width: width}
}

func (e env) title() string {
	t := oneLine(clean(e.opts.Title))
	if t == "" {
		return "Transcript"
	}
	return t
}

func (e env) exportedAt() time.Time {
	if e.opts.Now.IsZero() {
		return time.Now()
	}
	return e.opts.Now
}

// nilBlock reports whether b is nil, including a typed nil pointer stored in
// the interface.
func nilBlock(b transcript.Block) bool {
	if b == nil {
		return true
	}
	v := reflect.ValueOf(b)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	default:
		return false
	}
}

// safeRender renders a block and strips ANSI/control sequences. It never
// panics: a broken third-party block renders as nothing.
func safeRender(b transcript.Block, ctx transcript.Context) (lines []string) {
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	rendered := b.Render(ctx)
	lines = make([]string, 0, len(rendered))
	for _, line := range rendered {
		lines = append(lines, clean(line))
	}
	return trimBlankLines(lines)
}

func trimBlankLines(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

// joiner accumulates sections separated by exactly one blank line and always
// ends with a single newline.
type joiner struct {
	b     strings.Builder
	any   bool
	ended bool
}

func (j *joiner) add(section string) {
	section = strings.Trim(section, "\n")
	if strings.TrimSpace(section) == "" {
		return
	}
	j.separator()
	j.b.WriteString(section)
}

// addBytes is add for callers that keep their section in a reusable byte
// buffer; it avoids turning the section into a string first.
func (j *joiner) addBytes(section []byte) {
	section = bytes.Trim(section, "\n")
	if len(bytes.TrimSpace(section)) == 0 {
		return
	}
	j.separator()
	j.b.Write(section)
}

func (j *joiner) separator() {
	if j.any {
		j.b.WriteString("\n\n")
	}
	j.any = true
}

// String writes the trailing newline into the builder and returns its contents
// without copying. It is the last call made on a joiner.
func (j *joiner) String() string {
	if !j.any {
		return ""
	}
	if !j.ended {
		j.b.WriteByte('\n')
		j.ended = true
	}
	return j.b.String()
}

func duration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}
