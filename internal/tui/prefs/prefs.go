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

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

const (
	ThemeAuto = "auto"
	ThemeDark = "dark"
	ThemeLight = "light"

	MinWidth = 60
	MaxWidth = 200
)

type Display struct {
	Theme         string `json:"theme"`
	Width         int    `json:"width"`
	Compact       bool   `json:"compact"`
	ReducedMotion bool   `json:"reducedMotion"`
	Thinking      bool   `json:"thinking"`
	Tools         bool   `json:"tools"`
	Notifications bool   `json:"notifications"`
	Mouse        bool                `json:"mouse"`
	AltScreen    bool                `json:"altScreen"`
	ScreenReader bool                `json:"screenReader"`
	Keybindings  map[string][]string `json:"keybindings"`
}

func Defaults() Display {
	return Display{
		Theme:         ThemeAuto,
		Width:         0,
		Notifications: true,
		Mouse:         true,
		AltScreen:     true,
	}
}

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

	display := Defaults()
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
