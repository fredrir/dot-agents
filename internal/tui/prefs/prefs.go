// Package prefs persists the TUI's display preferences.
//
// Preferences live in one JSON file (the app chooses the path, for example
// ~/.pi/agent/dot-agents/display.json). A missing file is not an error: [Load] returns
// [Defaults]. Malformed JSON and invalid values for known fields are errors, while unknown
// fields are ignored so a newer version can add settings without breaking older ones.
//
// Width 0 means "use the terminal width". Any other width is clamped to MinWidth..MaxWidth.
// Theme is "auto", "dark" or "light" (case and surrounding space are normalized).
// Mouse and AltScreen default to true when absent from the file; ScreenReader defaults to false.
// Keybindings stores keymap overrides only; this package preserves them but does not validate
// them, keymap.From does that.
//
// Example file:
//
//	{
//	  "theme": "dark",
//	  "width": 120,
//	  "compact": false,
//	  "reducedMotion": false,
//	  "thinking": true,
//	  "tools": false,
//	  "notifications": true,
//	  "mouse": true,
//	  "altScreen": true,
//	  "screenReader": false,
//	  "keybindings": {"send": ["ctrl+enter"]}
//	}
package prefs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// utf8BOM is the byte order mark some editors write; JSON does not allow it.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

const (
	// ThemeAuto follows the terminal's light/dark background.
	ThemeAuto = "auto"
	// ThemeDark forces the dark palette.
	ThemeDark = "dark"
	// ThemeLight forces the light palette.
	ThemeLight = "light"

	// MinWidth is the smallest explicit transcript width.
	MinWidth = 60
	// MaxWidth is the largest explicit transcript width.
	MaxWidth = 200
)

// Display is the persistent TUI appearance and layout state.
type Display struct {
	Theme         string `json:"theme"`
	Width         int    `json:"width"`
	Compact       bool   `json:"compact"`
	ReducedMotion bool   `json:"reducedMotion"`
	Thinking      bool   `json:"thinking"`
	Tools         bool   `json:"tools"`
	Notifications bool   `json:"notifications"`
	// Mouse enables mouse reporting; AltScreen uses the alternate screen.
	// ScreenReader switches to the linear, labelled, non-animated presentation.
	Mouse        bool                `json:"mouse"`
	AltScreen    bool                `json:"altScreen"`
	ScreenReader bool                `json:"screenReader"`
	Keybindings  map[string][]string `json:"keybindings"`
}

// Defaults returns the preferences used before anything is saved: automatic theme, terminal
// width, thinking and tools hidden, notifications on, mouse and alternate screen on, and the
// screen-reader presentation off.
func Defaults() Display {
	return Display{
		Theme:         ThemeAuto,
		Width:         0,
		Notifications: true,
		Mouse:         true,
		AltScreen:     true,
	}
}

// Load reads path. A missing file returns [Defaults] and a nil error. Unknown JSON fields are
// ignored; known fields with the wrong type and invalid values are errors. The returned
// Display is normalized (theme lower-cased, width clamped).
func Load(path string) (Display, error) {
	if strings.TrimSpace(path) == "" {
		return Display{}, errors.New("prefs: empty path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Defaults(), nil
		}
		return Display{}, fmt.Errorf("prefs: read %s: %w", path, err)
	}

	// Start from the defaults so absent booleans and absent fields keep their default value
	// instead of decaying into Go zero values.
	display := Defaults()
	// Editors on Windows commonly save JSON with a UTF-8 BOM. encoding/json
	// rejects it, so strip it before decoding (and before TrimSpace, which does
	// not treat U+FEFF as whitespace).
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, utf8BOM))
	if bytes.Equal(trimmed, []byte("null")) {
		return display, nil
	}
	if err := json.Unmarshal(trimmed, &display); err != nil {
		return Display{}, fmt.Errorf("prefs: parse %s: %w", path, err)
	}
	display, err = Validate(display)
	if err != nil {
		return Display{}, fmt.Errorf("prefs: %s: %w", path, err)
	}
	return display, nil
}

// Validate normalizes and checks d. The returned Display has a canonical theme and a width of
// either 0 or MinWidth..MaxWidth. On error the returned Display is empty.
func Validate(d Display) (Display, error) {
	d.Theme = strings.ToLower(strings.TrimSpace(d.Theme))
	switch d.Theme {
	case ThemeAuto, ThemeDark, ThemeLight:
	default:
		return Display{}, fmt.Errorf("theme %q must be %q, %q or %q", d.Theme, ThemeAuto, ThemeDark, ThemeLight)
	}
	d.Width = clampWidth(d.Width)
	return d, nil
}

// Save validates d, then atomically writes it to path. Parent directories are created with
// mode 0700 and the file is written through a temporary file renamed into place with mode
// 0600, so readers never observe a partial file. Validation happens before anything is
// created or overwritten.
func Save(path string, d Display) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("prefs: empty path")
	}
	display, err := Validate(d)
	if err != nil {
		return fmt.Errorf("prefs: %w", err)
	}
	data, err := json.MarshalIndent(display, "", "  ")
	if err != nil {
		return fmt.Errorf("prefs: encode: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("prefs: create %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("prefs: create temporary file in %s: %w", dir, err)
	}
	name := tmp.Name()
	keep := true
	defer func() {
		if keep {
			_ = os.Remove(name)
		}
	}()

	closeWith := func(step string, cause error) error {
		_ = tmp.Close()
		return fmt.Errorf("prefs: %s %s: %w", step, name, cause)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return closeWith("chmod", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return closeWith("write", err)
	}
	if err := tmp.Sync(); err != nil {
		return closeWith("sync", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("prefs: close %s: %w", name, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("prefs: replace %s: %w", path, err)
	}
	keep = false
	return nil
}

func clampWidth(width int) int {
	switch {
	case width == 0:
		return 0
	case width < MinWidth:
		return MinWidth
	case width > MaxWidth:
		return MaxWidth
	default:
		return width
	}
}
