package configsource

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

type Format string

const (
	FormatJSON Format = "json"
	FormatLua Format = "lua"
)

func (f Format) String() string { return string(f) }

type Source struct {
	Path string
	Format Format
	File config.File
	Display *prefs.Display
	Keys map[string][]string
	Warnings []string
	Missing bool
}

func Load(explicit string) (Source, error) {
	path, format, err := Resolve(explicit)
	if err != nil {
		return Source{}, err
	}
	source := Source{Path: path, Format: format}
	if explicitPath(explicit) != "" {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return source, fmt.Errorf("%s: configuration file not found", path)
		} else if err != nil {
			return source, fmt.Errorf("%s: %w", path, err)
		}
	}
	switch format {
	case FormatLua:
		document, err := luaconfig.Load(path)
		if err != nil {
			return source, err
		}
		source.File = document.File
		source.Display = document.Display
		source.Keys = document.Keys
		source.Warnings = document.Warnings
		return source, nil
	case FormatJSON:
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if explicitPath(explicit) != "" {
				return source, fmt.Errorf("%s: configuration file not found", path)
			}
			source.Missing = true
			return source, nil
		case err != nil:
			return source, fmt.Errorf("%s: %w", path, err)
		case info.IsDir():
			return source, fmt.Errorf("%s: is a directory", path)
		}
		file, err := config.Load(path)
		if err != nil {
			return source, err
		}
		source.File = file
		_, source.Warnings = config.Parse(file.Subagents)
		return source, nil
	default:
		return source, fmt.Errorf("%s: unknown configuration format %q", path, format)
	}
}

func Resolve(explicit string) (path string, format Format, err error) {
	if path := explicitPath(explicit); path != "" {
		if luaconfig.IsLua(path) {
			return path, FormatLua, nil
		}
		return path, FormatJSON, nil
	}
	dir, err := ConfigDir()
	if err != nil {
		return "", "", err
	}
	lua := filepath.Join(dir, "init.lua")
	switch info, statErr := os.Stat(lua); {
	case statErr == nil && !info.IsDir():
		return lua, FormatLua, nil
	case statErr == nil:
		return "", "", fmt.Errorf("%s: is a directory", lua)
	case !errors.Is(statErr, os.ErrNotExist):
		return "", "", fmt.Errorf("%s: %w", lua, statErr)
	}
	return filepath.Join(dir, "settings.json"), FormatJSON, nil
}

func ConfigDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); dir != "" {
		return filepath.Join(dir, "dot-agents"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "dot-agents"), nil
}

func DefaultInitPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "init.lua"), nil
}

func InitPath(explicit string) (string, error) {
	if path := strings.TrimSpace(explicit); path != "" {
		return Expand(path), nil
	}
	path, format, err := Resolve("")
	if err != nil {
		return "", err
	}
	if format == FormatLua {
		return path, nil
	}
	return DefaultInitPath()
}

func Expand(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

func DisplayPath(layout paths.Layout) string {
	if layout.Home != "" {
		return filepath.Join(layout.Home, "display.json")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "dot-agents", "display.json")
}

func MergeDisplay(base prefs.Display, lua *prefs.Display, saved *prefs.Display, keys map[string][]string) prefs.Display {
	merged, err := MergeDisplayChecked(base, lua, saved, keys)
	if err == nil {
		return merged
	}
	fallback, fallbackErr := prefs.Validate(base)
	if fallbackErr != nil {
		return prefs.Defaults()
	}
	return fallback
}

func MergeDisplayChecked(base prefs.Display, lua *prefs.Display, saved *prefs.Display, keys map[string][]string) (prefs.Display, error) {
	display, err := prefs.Validate(base)
	if err != nil {
		return prefs.Display{}, err
	}
	if lua != nil {
		display, err = prefs.Validate(*lua)
		if err != nil {
			return prefs.Display{}, fmt.Errorf("lua display: %w", err)
		}
	}
	if saved != nil {
		display, err = prefs.Validate(*saved)
		if err != nil {
			return prefs.Display{}, fmt.Errorf("display.json: %w", err)
		}
	}

	var merged map[string][]string
	if lua != nil {
		merged = cloneKeys(lua.Keybindings)
	}
	if keys != nil {
		if merged == nil {
			merged = make(map[string][]string, len(keys))
		}
		for action, bindings := range keys {
			merged[action] = cloneBindings(bindings)
		}
	}
	if saved != nil {
		for action, bindings := range saved.Keybindings {
			if merged == nil {
				merged = make(map[string][]string, len(saved.Keybindings))
			}
			merged[action] = cloneBindings(bindings)
		}
	}
	switch {
	case merged != nil:
		display.Keybindings = merged
	case lua != nil || saved != nil:
		display.Keybindings = nil
	}
	return prefs.Validate(display)
}

func explicitPath(explicit string) string {
	var path string
	if path = strings.TrimSpace(explicit); path == "" {
		path = strings.TrimSpace(os.Getenv(config.EnvConfig))
	}
	if path == "" {
		return ""
	}
	return Expand(path)
}

func cloneKeys(source map[string][]string) map[string][]string {
	if source == nil {
		return nil
	}
	clone := make(map[string][]string, len(source))
	for action, bindings := range source {
		clone[action] = cloneBindings(bindings)
	}
	return clone
}

func cloneBindings(bindings []string) []string {
	if bindings == nil {
		return nil
	}
	clone := make([]string, len(bindings))
	copy(clone, bindings)
	return clone
}

func SetVersion(version string) {
	if version = strings.TrimSpace(version); version != "" {
		luaconfig.Version = version
	}
}

func init() {
	if info, ok := debug.ReadBuildInfo(); ok {
		switch version := info.Main.Version; version {
		case "", "(devel)":
		default:
			SetVersion(version)
		}
	}
}
