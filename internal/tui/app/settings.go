package app

// Settings panel: theme, reading width, display toggles and a keybinding
// editor. Every change applies immediately through m.setDisplay, which also
// persists display.json; invalid keymaps never reach the live map.

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type settingsRow int

const (
	settingsRowTheme settingsRow = iota
	settingsRowWidth
	settingsRowCompact
	settingsRowReducedMotion
	settingsRowThinking
	settingsRowTools
	settingsRowNotifications
	settingsRowMouse
	settingsRowAltScreen
	settingsRowScreenReader
	settingsRowModel
	settingsRowKeybindings
	settingsRowCount
)

const (
	settingsLabelWidth = 18
	settingsKeyName    = 18
	widthStep          = 4
	widthFirstStep     = 80

	// settingsStatusSaving is shown until prefsSavedMsg confirms the write.
	settingsStatusSaving = "saving…"
	settingsStatusSaved  = "saved"
)

func init() {
	registerCommand(palette.Item{Title: "/settings", Value: "settings"},
		func(m *Model) tea.Cmd { return m.openSettingsPanel(settingsRowTheme) })
	registerCommand(palette.Item{Title: "/theme", Value: "theme"},
		func(m *Model) tea.Cmd { return m.openSettingsPanel(settingsRowTheme) })
	registerCommand(palette.Item{Title: "/width", Value: "width"},
		func(m *Model) tea.Cmd { return m.openSettingsPanel(settingsRowWidth) })
	registerCommand(palette.Item{Title: "/compact", Value: "compact"},
		func(m *Model) tea.Cmd { return m.toggleCompact() })
	registerOverlay("settings-display", func(m *Model, event overlay.Event) tea.Cmd {
		return m.onSettingsDisplay(event)
	})
	registerOverlay("settings-save-keys", func(m *Model, event overlay.Event) tea.Cmd {
		return m.onSettingsSaveKeys(event)
	})
	registerOverlay("settings-onboard", func(m *Model, event overlay.Event) tea.Cmd {
		return m.openOnboardingModal()
	})
}

// settingsPanel is the centered preferences dialog. It owns an editable copy
// of the display preferences and the keymap overrides; app handlers validate
// and apply them.
type settingsPanel struct {
	display prefs.Display

	row      settingsRow
	rowTop   int
	listTop  int
	listRows int

	widthEdit  bool
	widthDraft string

	keysMode  bool
	keyRow    int
	keyListY  int
	keyListH  int
	keyOffset int

	base      *keymap.Map
	actions   []keymap.Action
	overrides map[string][]string

	keyCapture bool
	keyDraft   []string

	status    string
	err       string
	keyErr    string
	keyStatus string
	// saving and savingKeys track asynchronous preference writes so the panel
	// only reports success after prefsSavedMsg arrives.
	saving     bool
	savingKeys bool
}

var _ overlay.Modal = (*settingsPanel)(nil)

func newSettingsPanel(display prefs.Display, row settingsRow) *settingsPanel {
	base := keymap.Default()
	return &settingsPanel{
		display:   display,
		row:       row,
		base:      base,
		actions:   base.Actions(),
		overrides: b2CloneOverrides(display.Keybindings),
	}
}

func (s *settingsPanel) Kind() overlay.Kind { return overlay.Center }
func (s *settingsPanel) Title() string {
	if s.keysMode {
		return "Keybindings"
	}
	return "Settings"
}

// openSettingsPanel pushes a fresh panel, or focuses an already open one.
func (m *Model) openSettingsPanel(row settingsRow) tea.Cmd {
	if panel := m.settingsPanelInStack(); panel != nil {
		panel.row = row
		panel.keysMode = false
		return nil
	}
	return m.pushModal(newSettingsPanel(m.prefs(), row))
}

func (m *Model) settingsPanelInStack() *settingsPanel {
	for i := len(m.modals) - 1; i >= 0; i-- {
		if panel, ok := m.modals[i].(*settingsPanel); ok {
			return panel
		}
	}
	return nil
}

// onSettingsDisplay applies a live display change and persists it. The panel
// reports "saving…" until prefsSavedMsg confirms the write, so it never claims
// success before the asynchronous save finished.
func (m *Model) onSettingsDisplay(event overlay.Event) tea.Cmd {
	display, ok := event.Data.(prefs.Display)
	if !ok {
		return nil
	}
	normalized, err := prefs.Validate(display)
	panel := m.settingsPanelInStack()
	if err != nil {
		if panel != nil {
			panel.err = err.Error()
		}
		m.addIssue(IssueWarn, "display preferences were not changed", err.Error(), true, nil)
		return nil
	}
	if panel != nil {
		panel.display = normalized
		panel.err = ""
		panel.status = settingsStatusSaving
		panel.saving = true
	}
	return m.setDisplay(normalized)
}

// settingsSaveFinished reports the outcome of the asynchronous preference
// write to the settings panel, if one is still open. The issue added for a
// failure already tells the user, so the panel shows the error inline too.
func (m *Model) settingsSaveFinished(err error) {
	panel := m.settingsPanelInStack()
	if panel == nil {
		return
	}
	switch {
	case err != nil:
		if panel.saving {
			panel.status = ""
		}
		if panel.savingKeys {
			panel.keyStatus = ""
		}
		panel.err = err.Error()
	case panel.saving:
		panel.status = settingsStatusSaved
	case panel.savingKeys:
		panel.keyStatus = "keybindings saved"
	default:
		return
	}
	panel.saving, panel.savingKeys = false, false
}

// onSettingsSaveKeys validates the overrides as a whole before they reach the
// live keymap. Invalid maps stay in the editor with an aggregate error.
func (m *Model) onSettingsSaveKeys(event overlay.Event) tea.Cmd {
	overrides, ok := event.Data.(map[string][]string)
	if !ok {
		return nil
	}
	panel := m.settingsPanelInStack()
	if _, err := keymap.From(overrides); err != nil {
		if panel != nil {
			panel.keyErr = err.Error()
			panel.keyStatus = ""
		}
		m.addIssue(IssueWarn, "keybindings were not changed", err.Error(), true, nil)
		return nil
	}
	display := m.prefs()
	display.Keybindings = b2CloneOverrides(overrides)
	if panel != nil {
		panel.overrides = b2CloneOverrides(overrides)
		panel.keyErr = ""
		panel.keyStatus = settingsStatusSaving
		panel.savingKeys = true
	}
	return m.setDisplay(display)
}

func b2CloneOverrides(source map[string][]string) map[string][]string {
	if source == nil {
		return map[string][]string{}
	}
	clone := make(map[string][]string, len(source))
	for action, keys := range source {
		clone[action] = append([]string(nil), keys...)
	}
	return clone
}

func (s *settingsPanel) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if s.keysMode {
			return s.handleKeysKey(msg)
		}
		return s.handleMainKey(msg)
	case tea.PasteMsg:
		if s.widthEdit {
			s.appendWidthDigits(msg.Content)
		}
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			s.move(-3)
		case tea.MouseWheelDown:
			s.move(3)
		default:
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		s.click(msg.Y)
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

func (s *settingsPanel) handleMainKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	key := msg.String()
	if s.widthEdit {
		switch key {
		case "esc":
			s.widthEdit, s.widthDraft = false, ""
			return overlay.Event{}, nil, true
		case "enter":
			return s.applyWidthDraft(), nil, true
		case "backspace":
			if runes := []rune(s.widthDraft); len(runes) > 0 {
				s.widthDraft = string(runes[:len(runes)-1])
			}
			return overlay.Event{}, nil, true
		case "ctrl+u":
			s.widthDraft = ""
			return overlay.Event{}, nil, true
		default:
			for _, r := range msg.Text {
				if r >= '0' && r <= '9' {
					s.widthDraft += string(r)
				}
			}
			return overlay.Event{}, nil, true
		}
	}
	switch key {
	case "esc":
		return overlay.Close(), nil, true
	case "up", "k", "shift+tab":
		s.move(-1)
		return overlay.Event{}, nil, true
	case "down", "j", "tab":
		s.move(1)
		return overlay.Event{}, nil, true
	case "home", "g":
		s.row = 0
		return overlay.Event{}, nil, true
	case "end", "G":
		s.row = settingsRowCount - 1
		return overlay.Event{}, nil, true
	case "left", "h":
		return s.adjust(-1), nil, true
	case "right", "l", "enter", " ", "space":
		return s.activate(), nil, true
	case "+", "=":
		if s.row == settingsRowWidth {
			return s.stepWidth(1), nil, true
		}
	case "-", "_":
		if s.row == settingsRowWidth {
			return s.stepWidth(-1), nil, true
		}
	}
	if s.row == settingsRowWidth && !s.widthEdit {
		digits := ""
		for _, r := range msg.Text {
			if r >= '0' && r <= '9' {
				digits += string(r)
			}
		}
		if msg.Text == "" && msg.Code >= '0' && msg.Code <= '9' {
			digits = string(msg.Code)
		}
		if digits != "" {
			s.widthEdit, s.widthDraft = true, digits
			return overlay.Event{}, nil, true
		}
	}
	return overlay.Event{}, nil, true
}

func (s *settingsPanel) move(delta int) {
	if s.keysMode {
		s.keyRow = clamp(s.keyRow+delta, 0, max(len(s.actions)-1, 0))
		return
	}
	s.row = settingsRow(clamp(int(s.row)+delta, 0, int(settingsRowCount)-1))
}

func (s *settingsPanel) click(y int) {
	if s.keysMode {
		row := y - s.keyListY
		if row >= 0 && row < s.keyListH {
			s.keyRow = clamp(s.keyOffset+row, 0, max(len(s.actions)-1, 0))
		}
		return
	}
	row := y - s.listTop
	if row >= 0 && row < s.listRows {
		s.row = settingsRow(clamp(s.rowTop+row, 0, int(settingsRowCount)-1))
	}
}

// adjust handles left/right on the selected row.
func (s *settingsPanel) adjust(delta int) overlay.Event {
	switch s.row {
	case settingsRowTheme:
		order := []string{prefs.ThemeAuto, prefs.ThemeDark, prefs.ThemeLight}
		index := slices.Index(order, s.display.Theme)
		if index < 0 {
			index = 0
		}
		next := order[(index+delta+len(order))%len(order)]
		display := s.display
		display.Theme = next
		return s.changed(display)
	case settingsRowWidth:
		return s.stepWidth(delta)
	case settingsRowCompact, settingsRowReducedMotion, settingsRowThinking, settingsRowTools, settingsRowNotifications,
		settingsRowMouse, settingsRowAltScreen, settingsRowScreenReader:
		return s.toggle(s.row)
	case settingsRowModel, settingsRowKeybindings:
	case settingsRowCount:
		// Sentinel; move/click clamp to the last real row.
	}
	return overlay.Event{}
}

// activate handles enter/space on the selected row.
func (s *settingsPanel) activate() overlay.Event {
	switch s.row {
	case settingsRowWidth:
		s.widthEdit = true
		s.widthDraft = ""
		if s.display.Width > 0 {
			s.widthDraft = fmt.Sprint(s.display.Width)
		}
		s.err, s.status = "", ""
		return overlay.Event{}
	case settingsRowModel:
		return overlay.Event{Kind: "settings-onboard"}
	case settingsRowKeybindings:
		s.keysMode = true
		s.keyRow = 0
		s.keyOffset = 0
		s.keyErr, s.keyStatus = "", ""
		return overlay.Event{}
	case settingsRowTheme, settingsRowCompact, settingsRowReducedMotion,
		settingsRowThinking, settingsRowTools, settingsRowNotifications,
		settingsRowMouse, settingsRowAltScreen, settingsRowScreenReader:
		return s.adjust(1)
	case settingsRowCount:
		// Sentinel; activate is only reached for a real row.
	}
	return overlay.Event{}
}

func (s *settingsPanel) toggle(row settingsRow) overlay.Event {
	display := s.display
	switch row {
	case settingsRowCompact:
		display.Compact = !display.Compact
	case settingsRowReducedMotion:
		display.ReducedMotion = !display.ReducedMotion
	case settingsRowThinking:
		display.Thinking = !display.Thinking
	case settingsRowTools:
		display.Tools = !display.Tools
	case settingsRowNotifications:
		display.Notifications = !display.Notifications
	case settingsRowMouse:
		display.Mouse = !display.Mouse
	case settingsRowAltScreen:
		display.AltScreen = !display.AltScreen
	case settingsRowScreenReader:
		display.ScreenReader = !display.ScreenReader
	default:
		return overlay.Event{}
	}
	return s.changed(display)
}

func (s *settingsPanel) stepWidth(delta int) overlay.Event {
	display := s.display
	switch {
	case display.Width == 0 && delta < 0:
		return overlay.Event{}
	case display.Width == 0:
		display.Width = widthFirstStep
	default:
		display.Width += delta * widthStep
	}
	return s.changed(display)
}

func (s *settingsPanel) applyWidthDraft() overlay.Event {
	draft := strings.TrimSpace(s.widthDraft)
	s.widthEdit = false
	s.widthDraft = ""
	if draft == "" {
		display := s.display
		display.Width = 0
		return s.changed(display)
	}
	var width int
	if _, err := fmt.Sscanf(draft, "%d", &width); err != nil || width < 0 {
		s.err = "reading width must be a number"
		return overlay.Event{}
	}
	display := s.display
	display.Width = width
	return s.changed(display)
}

func (s *settingsPanel) appendWidthDigits(text string) {
	for _, r := range text {
		if r >= '0' && r <= '9' {
			s.widthDraft += string(r)
		}
	}
}

func (s *settingsPanel) changed(display prefs.Display) overlay.Event {
	normalized, err := prefs.Validate(display)
	if err != nil {
		s.err = err.Error()
		return overlay.Event{}
	}
	s.display = normalized
	s.err = ""
	s.status = settingsStatusSaving
	s.saving = true
	return overlay.Event{Kind: "settings-display", Data: normalized}
}

// --- keybindings editor -------------------------------------------------

func (s *settingsPanel) effectiveKeys(action keymap.Action) []string {
	if keys, ok := s.overrides[string(action)]; ok {
		return append([]string(nil), keys...)
	}
	return s.base.Keys(action)
}

func (s *settingsPanel) setOverride(action keymap.Action, keys []string) {
	defaults := s.base.Keys(action)
	if slices.Equal(defaults, keys) {
		delete(s.overrides, string(action))
		return
	}
	s.overrides[string(action)] = append([]string(nil), keys...)
}

func (s *settingsPanel) handleKeysKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	key := msg.String()
	if s.keyCapture {
		switch key {
		case "esc":
			s.keyCapture = false
			s.keyDraft = nil
			s.keyStatus = "edit cancelled"
		case "enter":
			s.commitKeyCapture()
		case "backspace":
			if len(s.keyDraft) > 0 {
				s.keyDraft = s.keyDraft[:len(s.keyDraft)-1]
			}
		case "ctrl+u":
			s.keyDraft = nil
		default:
			if strings.Contains(" "+strings.Join(s.keyDraft, " ")+" ", " "+key+" ") {
				s.keyErr = "duplicate key " + key
			} else {
				s.keyDraft = append(s.keyDraft, key)
			}
		}
		return overlay.Event{}, nil, true
	}
	switch key {
	case "esc":
		s.keysMode = false
		s.keyErr, s.keyStatus = "", ""
		return overlay.Event{}, nil, true
	case "up", "k":
		s.move(-1)
		return overlay.Event{}, nil, true
	case "down", "j":
		s.move(1)
		return overlay.Event{}, nil, true
	case "pgup":
		s.move(-8)
		return overlay.Event{}, nil, true
	case "pgdown":
		s.move(8)
		return overlay.Event{}, nil, true
	case "home", "g":
		s.keyRow = 0
		return overlay.Event{}, nil, true
	case "end", "G":
		s.keyRow = max(len(s.actions)-1, 0)
		return overlay.Event{}, nil, true
	case "enter":
		s.startKeyCapture(true)
		return overlay.Event{}, nil, true
	case "a":
		s.startKeyCapture(false)
		return overlay.Event{}, nil, true
	case "r":
		s.resetSelectedKeys()
		return overlay.Event{}, nil, true
	case "d":
		s.disableSelectedKeys()
		return overlay.Event{}, nil, true
	case "backspace":
		s.removeSelectedKey()
		return overlay.Event{}, nil, true
	case "ctrl+s":
		return s.saveKeys(), nil, true
	}
	return overlay.Event{}, nil, true
}

func (s *settingsPanel) selectedAction() (keymap.Action, bool) {
	if len(s.actions) == 0 {
		return "", false
	}
	return s.actions[clamp(s.keyRow, 0, len(s.actions)-1)], true
}

// startKeyCapture arms the selected action. replace starts from an empty
// binding, while add keeps the current keys and appends the captured one.
func (s *settingsPanel) startKeyCapture(replace bool) {
	action, ok := s.selectedAction()
	if !ok {
		return
	}
	s.keyCapture = true
	s.keyDraft = nil
	if !replace {
		s.keyDraft = s.effectiveKeys(action)
	}
	s.keyErr, s.keyStatus = "", "press a key"
}

func (s *settingsPanel) commitKeyCapture() {
	action, ok := s.selectedAction()
	if !ok {
		s.keyCapture = false
		return
	}
	s.keyCapture = false
	s.setOverride(action, s.keyDraft)
	s.keyStatus = "edited " + string(action)
	s.keyDraft = nil
}

func (s *settingsPanel) resetSelectedKeys() {
	action, ok := s.selectedAction()
	if !ok {
		return
	}
	delete(s.overrides, string(action))
	s.keyStatus = "reset " + string(action)
	s.keyErr = ""
}

func (s *settingsPanel) disableSelectedKeys() {
	action, ok := s.selectedAction()
	if !ok {
		return
	}
	s.overrides[string(action)] = []string{}
	s.keyStatus = "disabled " + string(action)
	s.keyErr = ""
}

func (s *settingsPanel) removeSelectedKey() {
	action, ok := s.selectedAction()
	if !ok {
		return
	}
	keys := s.effectiveKeys(action)
	if len(keys) == 0 {
		return
	}
	s.setOverride(action, keys[:len(keys)-1])
	s.keyStatus = "removed a key from " + string(action)
}

func (s *settingsPanel) saveKeys() overlay.Event {
	if _, err := keymap.From(s.overrides); err != nil {
		s.keyErr = err.Error()
		s.keyStatus = ""
		return overlay.Event{}
	}
	return overlay.Event{Kind: "settings-save-keys", Data: b2CloneOverrides(s.overrides)}
}

// --- rendering ----------------------------------------------------------

func (s *settingsPanel) Render(env overlay.Env) []string {
	if s.keysMode {
		return s.renderKeys(env)
	}
	return s.renderMain(env)
}

func (s *settingsPanel) renderMain(env overlay.Env) []string {
	t := settingsTheme(env)
	width := max(env.Width, 1)
	lines := []string{t.Faint.Render(fitWidth("Changes apply live and are saved immediately.", width))}

	statusLine := ""
	switch {
	case s.err != "":
		statusLine = t.Error.Render(fitWidth("✗ "+s.err, width))
	case s.status != "":
		statusLine = t.Success.Render(fitWidth("✓ "+s.status, width))
	case s.widthEdit:
		statusLine = t.Muted.Render(fitWidth("width: "+s.widthDraft+"  (enter apply, esc cancel)", width))
	}
	reserve := 0
	if statusLine != "" {
		reserve = 2
	}
	listHeight := max(env.Height-len(lines)-reserve, 1)
	top := clamp(int(s.row)-(listHeight-1), 0, max(int(settingsRowCount)-listHeight, 0))
	s.rowTop, s.listTop, s.listRows = top, len(lines), listHeight

	for i := 0; i < listHeight; i++ {
		row := settingsRow(top + i)
		if row >= settingsRowCount {
			break
		}
		marker := "  "
		if row == s.row {
			marker = "› "
		}
		text := marker + settingsPad(settingsLabel(row), settingsLabelWidth) + s.rowValue(row)
		if row == s.row {
			lines = append(lines, t.Selected.Render(fitWidth(text, width)))
		} else {
			lines = append(lines, t.Text.Render(fitWidth(text, width)))
		}
	}
	if statusLine != "" {
		lines = append(lines, "")
		lines = append(lines, statusLine)
	}
	return clampLines(lines, env.Height)
}

func settingsLabel(row settingsRow) string {
	switch row {
	case settingsRowTheme:
		return "Theme"
	case settingsRowWidth:
		return "Reading width"
	case settingsRowCompact:
		return "Compact display"
	case settingsRowReducedMotion:
		return "Reduced motion"
	case settingsRowThinking:
		return "Show thinking"
	case settingsRowTools:
		return "Show tools"
	case settingsRowNotifications:
		return "Notifications"
	case settingsRowMouse:
		return "Mouse"
	case settingsRowAltScreen:
		return "Alternate screen"
	case settingsRowScreenReader:
		return "Screen reader"
	case settingsRowModel:
		return "Model setup…"
	case settingsRowKeybindings:
		return "Keybindings…"
	default:
		return ""
	}
}

func (s *settingsPanel) rowValue(row settingsRow) string {
	switch row {
	case settingsRowTheme:
		return s.display.Theme
	case settingsRowWidth:
		if s.widthEdit {
			return s.widthDraft + "_"
		}
		if s.display.Width == 0 {
			return "terminal default"
		}
		return fmt.Sprintf("%d", s.display.Width)
	case settingsRowCompact:
		return onOff(s.display.Compact)
	case settingsRowReducedMotion:
		return onOff(s.display.ReducedMotion)
	case settingsRowThinking:
		return onOff(s.display.Thinking)
	case settingsRowTools:
		return onOff(s.display.Tools)
	case settingsRowNotifications:
		return onOff(s.display.Notifications)
	case settingsRowMouse:
		return onOff(s.display.Mouse)
	case settingsRowAltScreen:
		return onOff(s.display.AltScreen)
	case settingsRowScreenReader:
		return onOff(s.display.ScreenReader)
	case settingsRowModel:
		return "change provider, models and key"
	case settingsRowKeybindings:
		return "edit, reset or disable keys"
	default:
		return ""
	}
}

func (s *settingsPanel) renderKeys(env overlay.Env) []string {
	t := settingsTheme(env)
	width := max(env.Width, 1)
	lines := []string{t.Faint.Render(fitWidth("enter replace, a add, r reset, d disable, backspace remove, ctrl+s save, esc back", width))}

	statusLine := ""
	switch {
	case s.keyErr != "":
		statusLine = t.Error.Render(fitWidth("✗ "+s.keyErr, width))
	case s.keyCapture:
		statusLine = t.Accent.Render(fitWidth("capturing: "+s.capturePreview()+"  (enter done, esc cancel)", width))
	case s.keyStatus != "":
		statusLine = t.Success.Render(fitWidth("✓ "+s.keyStatus, width))
	}
	reserve := 0
	if statusLine != "" {
		reserve = 1
	}
	listHeight := max(env.Height-len(lines)-reserve, 1)
	top := clamp(s.keyRow-(listHeight-1), 0, max(len(s.actions)-listHeight, 0))
	s.keyOffset, s.keyListY, s.keyListH = top, len(lines), listHeight

	for i := 0; i < listHeight && top+i < len(s.actions); i++ {
		action := s.actions[top+i]
		keys := s.effectiveKeys(action)
		if s.keyCapture && top+i == s.keyRow {
			keys = s.keyDraft
		}
		current := "(disabled)"
		if len(keys) > 0 {
			current = strings.Join(keys, ", ")
		}
		marker := "  "
		if top+i == s.keyRow {
			marker = "› "
		}
		text := marker + settingsPad(string(action), settingsKeyName) + current
		if defaults := s.base.Keys(action); !slices.Equal(defaults, keys) {
			defaultText := "(disabled)"
			if len(defaults) > 0 {
				defaultText = strings.Join(defaults, ", ")
			}
			text += "   default: " + defaultText
		}
		if top+i == s.keyRow {
			lines = append(lines, t.Selected.Render(fitWidth(text, width)))
		} else {
			lines = append(lines, t.Text.Render(fitWidth(text, width)))
		}
	}
	if statusLine != "" {
		lines = append(lines, statusLine)
	}
	return clampLines(lines, env.Height)
}

func (s *settingsPanel) capturePreview() string {
	if len(s.keyDraft) == 0 {
		return "(none)"
	}
	return strings.Join(s.keyDraft, ", ")
}

func (s *settingsPanel) Footer(env overlay.Env) string {
	t := settingsTheme(env)
	hint := "↑/↓ rows, ←/→ change, enter edit, esc close"
	if s.keysMode {
		hint = "↑/↓ actions, enter replace, a add, r reset, d disable, ctrl+s save, esc back"
	}
	return fitWidth(t.Faint.Render(hint), max(env.Width, 1))
}

func (s *settingsPanel) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

// settingsTheme returns the dialog theme, falling back to the dark palette for
// tests that render a modal without an environment.
func settingsTheme(env overlay.Env) *theme.Theme {
	if env.Theme != nil {
		return env.Theme
	}
	return theme.New(true)
}

// settingsPad pads plain text to width cells, truncating when the label is longer.
func settingsPad(text string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) > width {
		return string(runes[:max(width-1, 0)]) + "…"
	}
	return text + strings.Repeat(" ", width-len(runes))
}
