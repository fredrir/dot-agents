package app

// Transcript export dialog: choose Markdown, plain text or HTML, confirm the
// destination directory and write the conversation with the export package.
// The dialog stays open on failure so the error and retry path remain visible.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

type exportRow int

const (
	exportRowFormat exportRow = iota
	exportRowPath
	exportRowThinking
	exportRowTools
	exportRowCount
)

func init() {
	registerAction(keymap.Export, func(m *Model) tea.Cmd { return m.openExportDialog() })
	registerCommand(palette.Item{Title: "/export", Value: "export"},
		func(m *Model) tea.Cmd { return m.openExportDialog() })
	registerOverlay("export-write", func(m *Model, event overlay.Event) tea.Cmd {
		return m.onExportWrite(event)
	})
	registerMessage(func(m *Model, msg exportWrittenMsg) tea.Cmd { return m.onExportWritten(msg) })
}

// exportWrittenMsg reports an export rendered and written off the UI thread.
type exportWrittenMsg struct {
	event  overlay.Event
	dialog *exportDialog
	path   string
	err    error
}

// b2ExportRequest is the payload of the "export-write" overlay event.
type b2ExportRequest struct {
	Format          export.Format
	Dir             string
	IncludeThinking bool
	IncludeTools    bool
	Width           int
}

type exportDialog struct {
	format          export.Format
	dir             string
	includeThinking bool
	includeTools    bool
	width           int

	row     exportRow
	rowTop  int
	listTop int

	status string
	err    string
}

var _ overlay.Modal = (*exportDialog)(nil)

func newExportDialog(m *Model) *exportDialog {
	dir := strings.TrimSpace(m.cwd())
	if home := strings.TrimSpace(m.layoutPaths().Home); home != "" {
		dir = filepath.Join(home, "exports")
	}
	if dir == "" {
		dir = "."
	}
	width := m.layout().Body.Dx()
	if width <= 0 {
		width = m.renderContext(0).Width
	}
	if width <= 0 {
		width = 80
	}
	display := m.prefs()
	return &exportDialog{
		dir: dir, width: width,
		includeThinking: display.Thinking, includeTools: display.Tools,
	}
}

func (d *exportDialog) Kind() overlay.Kind { return overlay.Center }
func (d *exportDialog) Title() string      { return "Export transcript" }

func (d *exportDialog) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return d.handleKey(msg), nil, true
	case tea.PasteMsg:
		if d.row == exportRowPath {
			d.dir += strings.ReplaceAll(strings.ReplaceAll(msg.Content, "\r", " "), "\n", " ")
			d.err = ""
		}
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			d.move(-1)
		case tea.MouseWheelDown:
			d.move(1)
		default:
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		row := msg.Y - d.listTop
		if row >= 0 && row < int(exportRowCount) {
			d.row = exportRow(clamp(d.rowTop+row, 0, int(exportRowCount)-1))
		}
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

func (d *exportDialog) handleKey(msg tea.KeyPressMsg) overlay.Event {
	key := msg.String()
	switch key {
	case "esc":
		return overlay.Close()
	case "enter", "ctrl+s":
		return d.request()
	case "up", "shift+tab":
		d.move(-1)
		return overlay.Event{}
	case "down", "tab":
		d.move(1)
		return overlay.Event{}
	case "pgup":
		d.row = 0
		return overlay.Event{}
	case "pgdown":
		d.row = exportRowCount - 1
		return overlay.Event{}
	case "home":
		d.row = 0
		return overlay.Event{}
	case "end":
		d.row = exportRowCount - 1
		return overlay.Event{}
	}
	if d.row == exportRowPath {
		switch key {
		case "backspace":
			if runes := []rune(d.dir); len(runes) > 0 {
				d.dir = string(runes[:len(runes)-1])
			}
		case "ctrl+u":
			d.dir = ""
		default:
			if text := msg.Text; text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
				d.dir += text
			}
		}
		d.err = ""
		return overlay.Event{}
	}
	switch key {
	case "left", "h":
		d.cycleFormat(-1)
		return overlay.Event{}
	case "right", "l":
		d.cycleFormat(1)
		return overlay.Event{}
	case "space", " ":
		d.toggle()
		return overlay.Event{}
	case "j":
		d.move(1)
		return overlay.Event{}
	case "k":
		d.move(-1)
		return overlay.Event{}
	}
	return overlay.Event{}
}

func (d *exportDialog) move(delta int) {
	d.row = exportRow(clamp(int(d.row)+delta, 0, int(exportRowCount)-1))
}

func (d *exportDialog) cycleFormat(delta int) {
	formats := []export.Format{export.Markdown, export.Text, export.HTML}
	index := 0
	for i, format := range formats {
		if format == d.format {
			index = i
		}
	}
	d.format = formats[(index+delta+len(formats))%len(formats)]
	d.err = ""
}

func (d *exportDialog) toggle() {
	switch d.row {
	case exportRowFormat:
		d.cycleFormat(1)
	case exportRowThinking:
		d.includeThinking = !d.includeThinking
	case exportRowTools:
		d.includeTools = !d.includeTools
	case exportRowPath:
	case exportRowCount:
		// Sentinel; move/click clamp to the last real row.
	}
}

func (d *exportDialog) request() overlay.Event {
	if strings.TrimSpace(d.dir) == "" {
		d.err = "choose a destination directory"
		return overlay.Event{}
	}
	return overlay.Event{
		Kind: "export-write",
		Data: b2ExportRequest{
			Format: d.format, Dir: d.dir, IncludeThinking: d.includeThinking,
			IncludeTools: d.includeTools, Width: d.width,
		},
	}
}

func (d *exportDialog) Render(env overlay.Env) []string {
	t := settingsTheme(env)
	width := max(env.Width, 1)
	lines := []string{t.Faint.Render(fitWidth("Exports the conversation on screen. Source text is used for Markdown and HTML.", width))}

	status := ""
	switch {
	case d.err != "":
		status = t.Error.Render(fitWidth("✗ "+d.err, width))
	case d.status != "":
		status = t.Success.Render(fitWidth("✓ "+d.status, width))
	}
	reserve := 0
	if status != "" {
		reserve = 2
	}
	available := max(env.Height-len(lines)-reserve, 1)
	top := clamp(int(d.row)-(available-1), 0, max(int(exportRowCount)-available, 0))
	d.rowTop, d.listTop = top, len(lines)

	for i := 0; i < available; i++ {
		row := exportRow(top + i)
		if row >= exportRowCount {
			break
		}
		marker := "  "
		if row == d.row {
			marker = "› "
		}
		text := marker + settingsPad(b2ExportRowLabel(row), settingsLabelWidth) + d.rowValue(row)
		if row == d.row {
			lines = append(lines, t.Selected.Render(fitWidth(text, width)))
		} else {
			lines = append(lines, t.Text.Render(fitWidth(text, width)))
		}
	}
	if status != "" {
		lines = append(lines, "")
		lines = append(lines, status)
	}
	return clampLines(lines, env.Height)
}

func b2ExportRowLabel(row exportRow) string {
	switch row {
	case exportRowFormat:
		return "Format"
	case exportRowPath:
		return "Destination"
	case exportRowThinking:
		return "Include thinking"
	case exportRowTools:
		return "Include tools"
	default:
		return ""
	}
}

func (d *exportDialog) rowValue(row exportRow) string {
	switch row {
	case exportRowFormat:
		return fmt.Sprintf("%s (%s)", b2FormatName(d.format), b2FormatExtension(d.format))
	case exportRowPath:
		return d.dir
	case exportRowThinking:
		return onOff(d.includeThinking)
	case exportRowTools:
		return onOff(d.includeTools)
	default:
		return ""
	}
}

func b2FormatName(format export.Format) string {
	switch format {
	case export.Text:
		return "Plain text"
	case export.HTML:
		return "HTML"
	default:
		return "Markdown"
	}
}

func b2FormatExtension(format export.Format) string {
	switch format {
	case export.Text:
		return ".txt"
	case export.HTML:
		return ".html"
	default:
		return ".md"
	}
}

func (d *exportDialog) Footer(env overlay.Env) string {
	t := settingsTheme(env)
	hint := "↑/↓ rows · ←/→ format · space toggle · enter export · esc close"
	return fitWidth(t.Faint.Render(hint), max(env.Width, 1))
}

func (d *exportDialog) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

func (m *Model) openExportDialog() tea.Cmd {
	if _, ok := m.modal().(*exportDialog); ok {
		return nil
	}
	return m.pushModal(newExportDialog(m))
}

func (m *Model) exportDialogInStack() *exportDialog {
	for i := len(m.modals) - 1; i >= 0; i-- {
		if dialog, ok := m.modals[i].(*exportDialog); ok {
			return dialog
		}
	}
	return nil
}

func (m *Model) onExportWrite(event overlay.Event) tea.Cmd {
	request, ok := event.Data.(b2ExportRequest)
	if !ok {
		return nil
	}
	// Snapshot everything the export needs before leaving Update; rendering and
	// the file write then happen in a Cmd rather than blocking the UI.
	width := request.Width
	if width <= 0 {
		width = 80
	}
	title, blocks, cwd := b2ExportTitle(m), append([]transcript.Block(nil), m.blocks()...), m.cwd()
	ctx := m.renderContext(width)
	ctx.Highlight = nil
	dialog := m.exportDialogInStack()
	return func() tea.Msg {
		path, err := writeTranscriptExport(request, title, blocks, ctx, cwd)
		return exportWrittenMsg{event: event, dialog: dialog, path: path, err: err}
	}
}

func (m *Model) onExportWritten(msg exportWrittenMsg) tea.Cmd {
	dialog := msg.dialog
	if m.exportDialogInStack() != dialog {
		dialog = nil
	}
	if msg.err != nil {
		if dialog != nil {
			dialog.err = msg.err.Error()
			dialog.status = ""
		}
		event := msg.event
		m.addIssue(IssueError, "transcript could not be exported", msg.err.Error(), true, func() tea.Cmd {
			return m.onExportWrite(event)
		})
		return m.notify("export failed: "+oneLine(msg.err.Error()), toastError)
	}
	if dialog != nil {
		dialog.err = ""
		dialog.status = "wrote " + msg.path
	}
	return m.notify("exported to "+msg.path, toastInfo)
}

// writeTranscriptExport renders a pre-captured transcript snapshot and writes
// it atomically: directories 0700, file 0600.
func writeTranscriptExport(request b2ExportRequest, title string, blocks []transcript.Block, ctx transcript.Context, cwd string) (string, error) {
	destination := strings.TrimSpace(request.Dir)
	if destination == "" {
		return "", fmt.Errorf("choose a destination directory")
	}
	if destination == "~" || strings.HasPrefix(destination, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			destination = filepath.Join(home, strings.TrimPrefix(destination, "~"))
		}
	}
	path, err := b2ExportFilePath(destination, title, request.Format)
	if err != nil {
		return "", err
	}
	width := ctx.Width
	if width <= 0 {
		width = 80
	}
	var buffer bytes.Buffer
	if err := export.Write(&buffer, blocks, ctx, export.Options{
		Title: title, Width: width,
		IncludeThinking: request.IncludeThinking, IncludeTools: request.IncludeTools,
		Theme: ctx.Theme, Format: request.Format, Cwd: cwd,
	}); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// b2ExportFilePath treats destination as a directory unless it already names a
// file or carries one of the export extensions.
func b2ExportFilePath(destination, title string, format export.Format) (string, error) {
	info, err := os.Stat(destination)
	switch {
	case err == nil && !info.IsDir():
		return destination, nil
	case err == nil && info.IsDir():
		return filepath.Join(destination, export.Filename(title, format, time.Now())), nil
	case err != nil && !os.IsNotExist(err):
		return "", err
	case b2KnownExportExtension(destination):
		return destination, nil
	default:
		return filepath.Join(destination, export.Filename(title, format, time.Now())), nil
	}
}

func b2KnownExportExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".txt", ".text", ".html", ".htm":
		return true
	default:
		return false
	}
}

func b2ExportTitle(m *Model) string {
	team := strings.TrimSpace(m.currentTeam())
	if team == "" {
		return "conversation"
	}
	return "conversation " + b2ShortID(team)
}

func b2ShortID(id string) string {
	runes := []rune(strings.TrimSpace(id))
	if len(runes) <= 8 {
		return string(runes)
	}
	return string(runes[:8])
}
