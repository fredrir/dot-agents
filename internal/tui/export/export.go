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

type Options struct {
	Title           string
	Width           int
	IncludeThinking bool
	IncludeTools    bool
	Theme           *theme.Theme

	Format Format
	Cwd string
	Now time.Time
}

func String(blocks []transcript.Block, ctx transcript.Context, opts Options) (string, error) {
	return render(blocks, ctx, opts)
}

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
