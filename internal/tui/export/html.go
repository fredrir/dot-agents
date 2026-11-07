package export

import (
	"html"
	"strings"

	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func renderHTML(blocks []transcript.Block, e env) string {
	p := e.theme.Palette
	scheme := "light"
	if e.theme.Dark {
		scheme = "dark"
	}
	bg := cssColor(p.Code, "#f6f7f9")
	surface := cssColor(p.Surface, "#f4f5f7")
	code := cssColor(p.Code, "#f6f7f9")
	fg := cssColor(p.Text, "#2b2f36")
	muted := cssColor(p.Muted, "#676d78")
	faint := cssColor(p.Faint, "#a2a7b0")
	rule := cssColor(p.Rule, "#e3e5e9")
	accent := cssColor(p.Accent, "#3567d6")
	agent := cssColor(p.Agent, "#7a4fcf")
	success := cssColor(p.Success, "#3d8b37")
	warning := cssColor(p.Warning, "#9a6700")
	errColor := cssColor(p.Error, "#c93648")
	if e.theme.Dark {
		bg = cssColor(p.Code, "#1d2025")
		surface = cssColor(p.Surface, "#22252b")
		code = cssColor(p.Code, "#1d2025")
		fg = cssColor(p.Text, "#d5d8de")
		muted = cssColor(p.Muted, "#8b929e")
		faint = cssColor(p.Faint, "#5d6470")
		rule = cssColor(p.Rule, "#33373f")
		accent = cssColor(p.Accent, "#7aa2f7")
		agent = cssColor(p.Agent, "#b79cf2")
		success = cssColor(p.Success, "#98c379")
		warning = cssColor(p.Warning, "#e5c07b")
		errColor = cssColor(p.Error, "#ef7a85")
	}

	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n")
	b.WriteString("<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<title>")
	b.WriteString(html.EscapeString(e.title()))
	b.WriteString("</title>\n<style>\n")
	b.WriteString(":root{color-scheme:" + scheme +
		";--bg:" + bg + ";--surface:" + surface + ";--code:" + code +
		";--fg:" + fg + ";--muted:" + muted + ";--faint:" + faint +
		";--rule:" + rule + ";--accent:" + accent + ";--agent:" + agent +
		";--success:" + success + ";--warning:" + warning + ";--error:" + errColor + "}\n")
	b.WriteString(`*{box-sizing:border-box}
html,body{margin:0;padding:0}
body{background:var(--bg);color:var(--fg);font:15px/1.55 ui-sans-serif,system-ui,-apple-system,"Segoe UI",sans-serif;padding:2rem 1rem}
header,main{max-width:900px;margin-left:auto;margin-right:auto}
header{border-bottom:1px solid var(--rule);padding-bottom:1rem;margin-bottom:1.5rem}
h1{font-size:1.6rem;line-height:1.25;margin:0 0 .4rem}
.meta{margin:.15rem 0;color:var(--muted);font-size:.82rem}
.meta code{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;color:var(--fg)}
.block{margin:1.1rem 0}
.role{font-weight:650;font-size:.78rem;letter-spacing:.04em;text-transform:uppercase;margin-bottom:.3rem}
.user{border-left:3px solid var(--accent);background:var(--surface);padding:.7rem .9rem;border-radius:6px}
.user .role{color:var(--accent)}
.assistant .role{color:var(--agent)}
.text{white-space:pre-wrap;overflow-wrap:anywhere}
details{border:1px solid var(--rule);border-radius:6px;padding:.55rem .8rem;background:var(--surface)}
details>summary{cursor:pointer;color:var(--muted);font-weight:600}
details[open]>summary{margin-bottom:.5rem}
.thinking .text{color:var(--muted);font-style:italic}
.tool.failed{border-color:var(--error)}
.tool.failed>summary{color:var(--error)}
.status{font-size:.75rem;font-weight:600;margin-left:.4rem;text-transform:uppercase;letter-spacing:.03em}
.status.failed{color:var(--error)}
.status.running{color:var(--warning)}
pre{margin:.45rem 0 0;padding:.7rem .8rem;background:var(--code);border:1px solid var(--rule);border-radius:5px;overflow-x:auto;white-space:pre-wrap;overflow-wrap:anywhere;font:13px/1.45 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
pre.diff .add{color:var(--success)}
pre.diff .del{color:var(--error)}
pre.diff .hunk{color:var(--accent)}
pre.diff .meta{color:var(--muted);font-weight:600}
.notice{border-left:3px solid var(--rule);padding:.25rem .75rem;color:var(--muted)}
.notice strong{color:var(--agent)}
.error{border-left:3px solid var(--error);background:var(--surface);padding:.6rem .8rem;border-radius:5px;color:var(--error)}
.marker{color:var(--faint);font-style:italic;font-size:.85rem}
@media (max-width:640px){body{padding:1rem}.user,details,.error{border-radius:4px}}
`)
	b.WriteString("</style>\n</head>\n<body>\n<header>\n<h1>")
	b.WriteString(html.EscapeString(e.title()))
	b.WriteString("</h1>\n")
	if cwd := oneLine(e.opts.Cwd); cwd != "" {
		b.WriteString("<p class=\"meta cwd\">cwd: <code>")
		b.WriteString(html.EscapeString(cwd))
		b.WriteString("</code></p>\n")
	}
	b.WriteString("<p class=\"meta exported\">Exported ")
	b.WriteString(html.EscapeString(e.exportedAt().Format("2006-01-02 15:04:05 MST")))
	b.WriteString("</p>\n</header>\n<main>\n")

	for _, block := range blocks {
		section := htmlBlock(block, e)
		if section == "" {
			continue
		}
		b.WriteString(section)
		b.WriteByte('\n')
	}

	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String()
}

func htmlBlock(b transcript.Block, e env) string {
	if nilBlock(b) {
		return ""
	}
	switch b := b.(type) {
	case *transcript.User:
		return htmlMessage("user", "You", b.Text)
	case *transcript.Prose:
		return htmlMessage("assistant", "Assistant", b.Text)
	case *transcript.Thinking:
		if !e.opts.IncludeThinking {
			return ""
		}
		return htmlThinking(b)
	case *transcript.Tool:
		if !e.opts.IncludeTools {
			return ""
		}
		return htmlTool(b)
	case *transcript.Notice:
		return htmlNotice(b)
	case *transcript.Failure:
		return htmlFailure(b)
	case *transcript.Marker:
		return htmlMarker(b)
	default:
		lines := safeRender(b, e.ctx)
		if len(lines) == 0 {
			return ""
		}
		return `<section class="block assistant"><pre class="output">` +
			html.EscapeString(strings.Join(lines, "\n")) + `</pre></section>`
	}
}

func htmlMessage(class, role, text string) string {
	var b strings.Builder
	b.WriteString(`<section class="block ` + class + `">`)
	b.WriteString(`<div class="role">` + html.EscapeString(role) + `</div>`)
	b.WriteString(`<div class="text">`)
	b.WriteString(html.EscapeString(strings.TrimSpace(clean(text))))
	b.WriteString(`</div></section>`)
	return b.String()
}

func htmlThinking(b *transcript.Thinking) string {
	summary := "Thinking"
	if d := duration(b.Took); d != "" {
		summary += " (" + d + ")"
	}
	text := strings.TrimSpace(clean(b.Text))
	var out strings.Builder
	out.WriteString(`<details class="block thinking">`)
	out.WriteString(`<summary>` + html.EscapeString(summary) + `</summary>`)
	if text != "" {
		out.WriteString(`<div class="text">` + html.EscapeString(text) + `</div>`)
	}
	out.WriteString(`</details>`)
	return out.String()
}

func htmlTool(b *transcript.Tool) string {
	name := oneLine(b.Name)
	if name == "" {
		name = "tool"
	}
	class := "block tool"
	if b.Failed {
		class += " failed"
	}
	var out strings.Builder
	out.WriteString(`<details class="` + class + `">`)
	out.WriteString(`<summary><strong>` + html.EscapeString(name) + `</strong>`)
	if label := oneLine(b.Label); label != "" {
		out.WriteString(` <span class="label">` + html.EscapeString(label) + `</span>`)
	}
	if summary := oneLine(b.Summary); summary != "" {
		out.WriteString(` — <span class="summary">` + html.EscapeString(summary) + `</span>`)
	}
	switch {
	case b.Failed:
		out.WriteString(` <span class="status failed">failed</span>`)
	case b.Running:
		out.WriteString(` <span class="status running">running</span>`)
	}
	out.WriteString(`</summary>`)

	output := strings.TrimRight(clean(b.Output), "\n")
	if strings.TrimSpace(output) != "" {
		hint := languageHint(b.Name)
		if hint == "diff" {
			out.WriteString(`<pre class="diff">`)
			out.WriteString(htmlDiff(output))
			out.WriteString(`</pre>`)
		} else {
			out.WriteString(`<pre class="output">`)
			out.WriteString(html.EscapeString(output))
			out.WriteString(`</pre>`)
		}
	}
	out.WriteString(`</details>`)
	return out.String()
}

func htmlNotice(b *transcript.Notice) string {
	sender := oneLine(b.Sender)
	if sender == "" {
		sender = "notice"
	}
	text := strings.TrimSpace(clean(b.Text))
	var out strings.Builder
	out.WriteString(`<div class="block notice"><strong>`)
	out.WriteString(html.EscapeString(sender))
	out.WriteString(`</strong>`)
	if text != "" {
		out.WriteString(`: <span class="text">`)
		out.WriteString(html.EscapeString(text))
		out.WriteString(`</span>`)
	}
	out.WriteString(`</div>`)
	return out.String()
}

func htmlFailure(b *transcript.Failure) string {
	text := strings.TrimSpace(clean(b.Text))
	var out strings.Builder
	out.WriteString(`<div class="block error"><strong>Error:</strong>`)
	if text != "" {
		out.WriteString(` <span class="text">`)
		out.WriteString(html.EscapeString(text))
		out.WriteString(`</span>`)
	}
	out.WriteString(`</div>`)
	return out.String()
}

func htmlMarker(b *transcript.Marker) string {
	text := strings.TrimSpace(clean(b.Text))
	if text == "" {
		return ""
	}
	return `<div class="block marker">` + html.EscapeString(text) + `</div>`
}

// htmlDiff emits one escaped span per diff line. File headers, hunk headers,
// additions and deletions get classes so the inline stylesheet can colour them.
func htmlDiff(output string) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	var b strings.Builder
	for i, line := range lines {
		class := ""
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			class = "meta"
		case strings.HasPrefix(line, "@@"):
			class = "hunk"
		case strings.HasPrefix(line, "+"):
			class = "add"
		case strings.HasPrefix(line, "-"):
			class = "del"
		}
		if class != "" {
			b.WriteString(`<span class="` + class + `">`)
			b.WriteString(html.EscapeString(line))
			b.WriteString(`</span>`)
		} else {
			b.WriteString(html.EscapeString(line))
		}
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// cssColor accepts only hex colours so a custom theme cannot inject arbitrary
// CSS into the standalone document.
func cssColor(value, fallback string) string {
	value = strings.TrimSpace(value)
	if len(value) < 4 || len(value) > 9 || value[0] != '#' {
		return fallback
	}
	for _, r := range value[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return fallback
		}
	}
	return value
}
