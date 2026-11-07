// Package configsource resolves and loads the one configuration a dot-agents
// process uses, whether it is JSON (settings.json) or Lua 5.5 (init.lua).
//
// Resolution order:
//
//  1. the explicit path passed by the caller (--config)
//  2. DOT_AGENTS_CONFIG
//  3. $XDG_CONFIG_HOME/dot-agents/init.lua when it exists
//  4. $XDG_CONFIG_HOME/dot-agents/settings.json
//
// A leading ~/ in an explicit path or DOT_AGENTS_CONFIG is expanded to the
// user's home directory, because those values can reach the process unexpanded
// (shell assignments, unit files, scripts).
//
// Without XDG_CONFIG_HOME the directory is ~/.config/dot-agents. A missing
// explicit file is an error. A missing default settings.json is not: [Load]
// returns a [Source] with Missing set and an empty [config.File], so first-run
// code can offer setup.
//
// JSON files are loaded with [config.Load]. Lua files are loaded with
// [luaconfig.Load], which requires the reference Lua 5.5 interpreter; there is
// no fallback to an older Lua. The format of an explicit file is decided by
// [luaconfig.IsLua], so extensionless files are sniffed by content.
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

// Format identifies the on-disk configuration syntax.
type Format string

const (
	// FormatJSON is a settings.json file.
	FormatJSON Format = "json"
	// FormatLua is an init.lua file evaluated with Lua 5.5.
	FormatLua Format = "lua"
)

func (f Format) String() string { return string(f) }

// Source is one resolved and loaded configuration.
type Source struct {
	// Path is the configuration file, whether or not it exists.
	Path string
	// Format is the syntax that was (or would be) used.
	Format Format
	// File is the provider/model configuration. It is empty when Missing.
	File config.File
	// Display is the Lua display section, or nil for JSON and for Lua files
	// without a display section.
	Display *prefs.Display
	// Keys is the Lua keymap overrides (including display.keybindings), or nil.
	Keys map[string][]string
	// Warnings are non-fatal settings warnings, each prefixed with the file.
	Warnings []string
	// Missing reports a default JSON configuration that does not exist.
	Missing bool
}

// Load resolves the configuration and loads it. explicit is the --config
// value; empty means use DOT_AGENTS_CONFIG or the default location. A leading
// ~/ is expanded in both.
//
// On a load error the returned Source still carries Path and Format, so the
// caller can show and edit the file that failed.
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

// Resolve returns the path and format Load will use without reading the
// configuration. The default prefers init.lua over settings.json.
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

// ConfigDir returns $XDG_CONFIG_HOME/dot-agents, or ~/.config/dot-agents.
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

// DefaultInitPath is the Lua file "config init" creates when resolution does
// not already select one.
func DefaultInitPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "init.lua"), nil
}

// InitPath is the file "config init" writes. An explicit path is returned as
// given (with ~/ expanded), so "config init --config custom/init.lua" creates
// exactly that file. Without one it is the resolved Lua path, or
// DefaultInitPath when the current resolution is JSON.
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

// Expand expands a leading ~/ (or a lone ~) to the user's home directory. Other
// paths, including ~user/..., are returned unchanged. Use it for every path a
// user typed or exported; the XDG default locations need no expansion.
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

// DisplayPath is where the TUI persists runtime display preferences. It lives
// beside the app state, falling back to the user config directory when the
// layout has no home.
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

// MergeDisplay combines display layers in increasing precedence:
//
//  1. base, normally [prefs.Defaults]
//  2. Lua display, when non-nil
//  3. persisted display.json, when non-nil
//
// display.json is runtime state written by the settings UI, so a saved display
// replaces both base and Lua display wholesale. With no saved display a Lua
// display replaces base, and a nil Lua display keeps base/saved unchanged.
//
// Keybindings merge per action instead of wholesale: lua.Display.Keybindings
// first, then keys (top-level Lua keys win over display.keybindings), then
// saved.Keybindings, so a runtime remap wins over the configuration file. An
// empty list still means "disable this action", while nil means "not
// overridden".
//
// The result is normalized with [prefs.Validate]. Use [MergeDisplayChecked]
// when the caller can surface a validation error instead of falling back.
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

// MergeDisplayChecked is [MergeDisplay] with the validation error. Invalid
// themes or widths are reported instead of silently producing a zero display.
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

// SetVersion makes a build version available to Lua configurations as
// dotagents.version. Empty values are ignored, so development builds keep
// "dev".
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
