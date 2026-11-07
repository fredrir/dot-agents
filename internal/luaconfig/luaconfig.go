// Package luaconfig loads dot-agents settings from a Lua 5.5 configuration file.
//
// A configuration is an ordinary Lua chunk that returns one table. The chunk may
// use locals, functions, loops, conditionals, comments, string concatenation and
// the dotagents helper table to build that table. The returned table mirrors
// the JSON settings file (model, thinking, providers, subagents) and adds two
// optional sections: display (the TUI's display preferences) and keys (keymap
// overrides). Unknown fields are rejected so a typo cannot silently change
// nothing.
//
// # Runtime
//
// The loader executes configurations with the reference Lua 5.5 interpreter as a
// short-lived child process. The process reads the configuration from stdin,
// evaluates it in a restricted environment, and prints the returned table as
// JSON on stdout. This choice is deliberate:
//
//   - Lua 5.5 is a hard requirement. The mature pure-Go VMs implement older
//     language versions (gopher-lua: 5.1, arnodel/golua and speedata/go-lua:
//     5.3/5.4). The only credible pure-Go 5.5 VM found at the time of writing
//     (github.com/iceisfun/golua/v2, Lua 5.5.0) is a young, single-maintainer
//     project with a tiny adoption base and deliberate semantic differences
//     from the reference implementation. Using it for the primary configuration
//     path would make a typo-prone config format depend on an experimental
//     interpreter.
//   - The reference interpreter gives exact Lua 5.5 semantics, including error
//     line numbers, standard-library edge cases and the byte-for-byte behavior
//     users know from the lua command.
//   - The child process is isolated: a crash, an infinite loop or a stack
//     overflow cannot take down the TUI. The loader enforces a wall-clock
//     deadline and kills the process on expiry.
//   - No cgo, no new Go dependency, no interpreter linked into the binary.
//
// The cost is a runtime dependency. [Load] looks for lua5.5, lua5.5.1,
// lua5.5.0, lua55 and finally lua on PATH and accepts only a version reporting
// Lua 5.5.x. Set DOT_AGENTS_LUA to choose a specific executable; when it is set,
// no other candidate is tried. A missing or older interpreter is a clear error
// ([ErrNoInterpreter] or [ErrInterpreterVersion]); the loader never silently
// falls back to Lua 5.1/5.4.
//
// # Sandbox
//
// The child interpreter itself is only a transport. User code runs in a fresh
// environment (the env argument of Lua's load) containing base essentials, the
// table, string, math and utf8 libraries, and the dotagents table. It does not
// contain io, os, package, debug, coroutine, require, dofile, loadfile, load,
// loadstring, print, warn, collectgarbage or arg. Dot-agents exposes only:
//
//	dotagents.env(name)        read an environment variable ("" when unset)
//	dotagents.merge(base, over) deep-merge two tables into a new table
//	dotagents.home              the user's home directory
//	dotagents.config_dir        the directory containing the config file
//	dotagents.cwd               the process working directory
//	dotagents.version           the dot-agents version
//
// There is no filesystem write, process execution or network access. String and
// table conversion is bounded (32 levels, 10000 values and keys, 1 MiB per string,
// 8 MiB of strings in total) and cyclic tables are rejected. The source is capped
// at 8 MiB. [Timeout] bounds the whole evaluation; the default is two seconds.
//
// # Errors
//
// Lua compile and runtime errors keep the interpreter's path:line form, for
// example "init.lua:12: attempt to call a nil value (global 'os')". Type errors
// name the offending table path, for example
// "init.lua: providers.ntnu.models[0].id: must be a string, got number".
// Validation errors from [config.File.Validate] and [prefs.Validate] are
// returned together with the file path, one per line.
//
// # Example
//
// The [Example] constant is a complete, valid starter configuration. Write it to
// $XDG_CONFIG_HOME/dot-agents/init.lua (or any path chosen with --config) and
// edit it. A missing file is an error; use [IsLua] to decide whether a configured
// path should be parsed as Lua or JSON.
package luaconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

// Document is one parsed Lua configuration.
type Document struct {
	// File is the provider/model configuration, validated with config.File.Validate.
	File config.File
	// Display is the optional display section, normalized by prefs.Validate. It
	// is nil when the file has no display section. Keybindings contains the
	// merged display.keybindings and top-level keys overrides.
	Display *prefs.Display
	// Keys contains keymap overrides from the keys section (and display.keybindings),
	// action name to key strings. It is nil when there are no overrides.
	Keys map[string][]string
	// Warnings contains non-fatal settings warnings, for example unknown
	// subagents fields. Each warning is prefixed with the file name.
	Warnings []string
}

// ErrNoInterpreter reports that no Lua 5.5 executable could be found.
var ErrNoInterpreter = errors.New("luaconfig: Lua 5.5 interpreter not found")

// ErrInterpreterVersion reports that an interpreter was found but is not Lua 5.5.
var ErrInterpreterVersion = errors.New("luaconfig: Lua 5.5 required")

// Timeout bounds one configuration evaluation, including interpreter startup.
// It is a variable so embedders and tests can shorten it; do not change it while
// Load is running in another goroutine. A non-positive value means two seconds.
var Timeout = 2 * time.Second

const maxSourceBytes = 8 << 20

// Version is reported to configurations as dotagents.version. The command sets
// it to the build version at startup; the default is "dev".
var Version = "dev"

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Load reads and evaluates the Lua configuration at path.
//
// A missing or unreadable file is an error. Errors include the file path; use
// [LoadBytes] when the source is already in memory.
func Load(path string) (Document, error) {
	path = filepath.Clean(path)
	if path == "" || path == "." {
		return Document{}, errors.New("luaconfig: empty path")
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxSourceBytes {
		return Document{}, fmt.Errorf("%s: configuration is larger than %d bytes", path, maxSourceBytes)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return Document{}, fmt.Errorf("%s: %w", path, err)
	}
	return load(path, src, filepath.Dir(path))
}

// LoadBytes evaluates Lua configuration source. name is used in error messages
// and as the Lua chunk name; an empty name becomes "init.lua". config_dir is the
// directory part of name ("." for a bare file name).
func LoadBytes(name string, src []byte) (Document, error) {
	if strings.TrimSpace(name) == "" {
		name = "init.lua"
	}
	return load(name, src, filepath.Dir(name))
}

func load(name string, src []byte, configDir string) (Document, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return Document{}, errors.New("luaconfig: name contains NUL")
	}
	src = bytes.TrimPrefix(src, utf8BOM)
	if len(src) > maxSourceBytes {
		return Document{}, fmt.Errorf("%s: configuration is larger than %d bytes", name, maxSourceBytes)
	}
	interpreter, err := Interpreter()
	if err != nil {
		return Document{}, fmt.Errorf("%s: %w", name, err)
	}
	raw, err := evaluate(interpreter, name, configDir, src)
	if err != nil {
		return Document{}, err
	}
	return decodeDocument(name, raw)
}

// IsLua reports whether path should be loaded as Lua rather than JSON.
//
// A .lua extension (case-insensitive) is Lua and a .json extension is JSON. For
// any other name the file is sniffed: valid JSON is JSON, and a non-JSON file
// that looks like a Lua chunk (a return/local/comment/dotagents marker, or an
// assignment) is Lua. A missing or unreadable extensionless file is not Lua.
func IsLua(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".lua":
		return true
	case ".json":
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	raw = bytes.TrimSpace(bytes.TrimPrefix(raw, utf8BOM))
	if len(raw) == 0 {
		return false
	}
	if json.Valid(raw) {
		return false
	}
	head := raw
	if len(head) > 4096 {
		head = head[:4096]
	}
	lower := bytes.ToLower(head)
	for _, marker := range [][]byte{
		[]byte("return"), []byte("local "), []byte("--"), []byte("dotagents."), []byte("function "),
	} {
		if bytes.HasPrefix(lower, marker) || bytes.Contains(lower, marker) {
			return true
		}
	}
	return bytes.Contains(head, []byte("="))
}
