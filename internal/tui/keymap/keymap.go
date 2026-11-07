// Package keymap defines the configurable keybindings of the TUI.
//
// The app owns routing: it asks [Map.Action] what a key means and then runs that action in
// the current context. Keys are plain strings in the form produced by Bubble Tea's
// tea.KeyPressMsg.String(), for example "enter", "ctrl+t" or "shift+enter". The map only
// describes bindings; it does not handle text editing. Composer and textarea keys (arrows,
// ctrl+a, ctrl+w, ctrl+z, ...) deliberately stay out of this package.
//
// Defaults:
//
//	send              enter
//	newline           shift+enter, ctrl+j
//	queue             alt+enter    (hold until the current turn settles)
//	queue-recall      alt+up       (pull the newest held message back)
//	cancel            esc
//	quit              ctrl+d
//	clear             ctrl+c
//	help              ?
//	commands          /            (prefix hint, handled by the app)
//	palette           ctrl+k       (opens the command palette)
//	dismiss-issue     alt+x        (ctrl+shift+x collapses without Kitty)
//	thinking-level    shift+tab
//	history           ctrl+r
//	search            ctrl+f
//	search-next       n
//	search-prev       N
//	toggle-thinking   ctrl+t
//	toggle-tools      ctrl+o
//	expand            ctrl+e
//	output            ctrl+x
//	agents            ctrl+g
//	timeline          ctrl+y
//	mode              alt+m, ctrl+m  (smart/plan/auto/normal)
//	plan              alt+p
//	rewind            alt+w
//	sessions          alt+s
//	export            alt+e
//	preferences       ctrl+,
//	scroll-up         ctrl+up
//	scroll-down       ctrl+down
//	page-up           pgup
//	page-down         pgdown
//	bottom            ctrl+end
//	back              esc          (shares esc with cancel)
//	queue-edit        ctrl+q
//	retry             alt+r        (ctrl+r is history)
//	attach            alt+a        (ctrl+a would move the composer caret)
//	shell             !            (prefix hint, handled by the app)
//	editor            alt+v
//	complete          tab
//	copy              alt+c
//	interrupt         alt+i
//
// No default uses a ctrl+shift+letter chord. Without the Kitty keyboard protocol most
// terminals report those chords as the unshifted ctrl key (ctrl+shift+c arrives as ctrl+c,
// which clears or quits), so the defaults use alt+letter where a plain ctrl chord is already
// taken or would collide with prompt editing. The alt defaults avoid the common readline and
// textarea editing keys alt+b, alt+f, alt+d, alt+backspace and alt+delete.
//
// Mode has two bindings: alt+m is the default hint and works everywhere; ctrl+m is a
// secondary alias for terminals that support the Kitty keyboard protocol. Plain terminals
// send enter for ctrl+m, so [Map.Hint] deliberately reports alt+m.
//
// Two defaults share esc: cancel and back. [Map.Action] resolves shared keys to the action
// that comes first in the binding order, so esc reports cancel; the app should consult its own
// state (or [Map.Keys]) when the distinction matters. "commands" and "shell" are prefix
// characters rather than stand-alone actions: the app checks them while composing a prompt.
package keymap

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Action identifies one app command that can be bound to keys.
type Action string

// Actions understood by the map. Names match their string values and are used in JSON
// overrides (see [Map.Overrides] and [From]).
const (
	Send           Action = "send"
	Newline        Action = "newline"
	Cancel         Action = "cancel"
	Quit           Action = "quit"
	Clear          Action = "clear"
	Help           Action = "help"
	Commands       Action = "commands"
	Palette        Action = "palette"
	DismissIssue   Action = "dismiss-issue"
	ThinkingLevel  Action = "thinking-level"
	History        Action = "history"
	Search         Action = "search"
	SearchNext     Action = "search-next"
	SearchPrev     Action = "search-prev"
	ToggleThinking Action = "toggle-thinking"
	ToggleTools    Action = "toggle-tools"
	Expand         Action = "expand"
	Output         Action = "output"
	Agents         Action = "agents"
	Timeline       Action = "timeline"
	Mode           Action = "mode"
	Plan           Action = "plan"
	Rewind         Action = "rewind"
	Sessions       Action = "sessions"
	Export         Action = "export"
	Preferences    Action = "preferences"
	ScrollUp       Action = "scroll-up"
	ScrollDown     Action = "scroll-down"
	PageUp         Action = "page-up"
	PageDown       Action = "page-down"
	Bottom         Action = "bottom"
	Back           Action = "back"
	QueueEdit      Action = "queue-edit"
	Queue          Action = "queue"
	QueueRecall    Action = "queue-recall"
	Retry          Action = "retry"
	Attach         Action = "attach"
	Shell          Action = "shell"
	Editor         Action = "editor"
	Complete       Action = "complete"
	Copy           Action = "copy"
	Interrupt      Action = "interrupt"
)

// actionOrder is the precedence order for [Map.Action] when two actions share a key. It also
// keeps the defaults and overrides deterministic. esc is deliberately resolved to cancel
// before back. queue is resolved before newline so an old config that still lists alt+enter
// under newline cannot hide the queue action.
var actionOrder = []Action{
	Send, Queue, QueueRecall, Newline, Cancel, Quit, Clear, Help, Commands, Palette, DismissIssue, ThinkingLevel,
	History, Search, SearchNext,
	SearchPrev, ToggleThinking, ToggleTools, Expand, Output, Agents, Timeline, Mode, Plan,
	Rewind, Sessions, Export, Preferences, ScrollUp, ScrollDown, PageUp, PageDown, Bottom,
	Back, QueueEdit, Retry, Attach, Shell, Editor, Complete, Copy, Interrupt,
}

// defaultBindings is the built-in table documented in the package comment. Do not mutate it;
// Default and From copy it.
var defaultBindings = map[Action][]string{
	Send:           {"enter"},
	Newline:        {"shift+enter", "ctrl+j"},
	Cancel:         {"esc"},
	Quit:           {"ctrl+d"},
	Clear:          {"ctrl+c"},
	Help:           {"?"},
	Commands:       {"/"},
	Palette:        {"ctrl+k"},
	DismissIssue:   {"alt+x"},
	ThinkingLevel:  {"shift+tab"},
	History:        {"ctrl+r"},
	Search:         {"ctrl+f"},
	SearchNext:     {"n"},
	SearchPrev:     {"N"},
	ToggleThinking: {"ctrl+t"},
	ToggleTools:    {"ctrl+o"},
	Expand:         {"ctrl+e"},
	Output:         {"ctrl+x"},
	Agents:         {"ctrl+g"},
	Timeline:       {"ctrl+y"},
	Mode:           {"alt+m", "ctrl+m"},
	Plan:           {"alt+p"},
	Rewind:         {"alt+w"},
	Sessions:       {"alt+s"},
	Export:         {"alt+e"},
	Preferences:    {"ctrl+,"},
	ScrollUp:       {"ctrl+up"},
	ScrollDown:     {"ctrl+down"},
	PageUp:         {"pgup"},
	PageDown:       {"pgdown"},
	Bottom:         {"ctrl+end"},
	Back:           {"esc"},
	QueueEdit:      {"ctrl+q"},
	Queue:          {"alt+enter"},
	QueueRecall:    {"alt+up"},
	Retry:          {"alt+r"},
	Attach:         {"alt+a"},
	Shell:          {"!"},
	Editor:         {"alt+v"},
	Complete:       {"tab"},
	Copy:           {"alt+c"},
	Interrupt:      {"alt+i"},
}

var actionSet = func() map[string]Action {
	set := make(map[string]Action, len(actionOrder))
	for _, action := range actionOrder {
		set[string(action)] = action
	}
	return set
}()

var namedKeys = map[string]bool{
	"enter": true, "esc": true, "tab": true, "space": true,
	"up": true, "down": true, "left": true, "right": true,
	"pgup": true, "pgdown": true, "home": true, "end": true,
	"delete": true, "backspace": true,
}

// punctuationAliases let bindings spell a key whose character is awkward in config, for
// example "ctrl+comma". They normalize to the character Bubble Tea actually reports.
var punctuationAliases = map[string]string{
	"comma": ",",
}

// Map is an immutable action-to-keys mapping. Create one with [Default] or [From]; the zero
// value has no bindings and is safe to query.
type Map struct {
	bindings map[Action][]string
	index    map[string]Action
}

// Default returns the built-in keymap.
func Default() *Map { return newMap(defaultBindings) }

// From returns the default keymap with per-action overrides applied. Override values replace
// the defaults for that action; an empty (or nil) list disables the action. Action names come
// from [Map.Actions] / the Action constants and must be exact.
//
// Keys are normalized to lower-case modifiers in the order ctrl, alt, shift. A single rune is
// case-sensitive (n and N are different keys), named keys are lower-case, and a literal space
// becomes "space". Duplicate keys within one action are rejected; the same key may appear on
// two actions because the app resolves those by context (the defaults do this with esc).
//
// All problems are reported together in one error; in that case the returned Map is nil.
func From(overrides map[string][]string) (*Map, error) {
	bindings := cloneBindings(defaultBindings)
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)

	var problems []string
	for _, name := range names {
		action, ok := actionSet[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("unknown action %q", name))
			continue
		}
		rawKeys := overrides[name]
		keys := make([]string, 0, len(rawKeys))
		seen := make(map[string]bool, len(rawKeys))
		for _, rawKey := range rawKeys {
			key, err := parseKey(rawKey)
			if err != nil {
				problems = append(problems, fmt.Sprintf("action %q: invalid key %q: %v", name, rawKey, err))
				continue
			}
			if seen[key] {
				problems = append(problems, fmt.Sprintf("action %q: duplicate key %q", name, key))
				continue
			}
			seen[key] = true
			keys = append(keys, key)
		}
		bindings[action] = keys
	}
	if len(problems) > 0 {
		return nil, &invalidError{problems: problems}
	}
	return newMap(bindings), nil
}

// Action reports which action a key triggers. key may use any modifier spelling accepted by
// [From] and is normalized before lookup. When two actions share a key, the action first in
// the map's precedence order wins (esc is cancel, not back).
func (m *Map) Action(key string) (Action, bool) {
	if m == nil || m.index == nil {
		return "", false
	}
	normalized, err := parseKey(key)
	if err != nil {
		return "", false
	}
	action, ok := m.index[normalized]
	return action, ok
}

// Keys returns a copy of the keys bound to action, in binding order. A disabled or unknown
// action returns nil.
func (m *Map) Keys(action Action) []string {
	if m == nil || m.bindings == nil {
		return nil
	}
	keys, ok := m.bindings[action]
	if !ok || len(keys) == 0 {
		return nil
	}
	return append([]string(nil), keys...)
}

// Hint returns the first binding of action, ready to show in a footer or palette, or "" when
// the action is unknown or disabled.
func (m *Map) Hint(action Action) string {
	keys := m.Keys(action)
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

// Overrides returns only the actions whose bindings differ from the defaults, in the form
// accepted by [From]. A disabled action has an empty (but non-nil) slice, so the result
// round-trips through From and through JSON.
func (m *Map) Overrides() map[string][]string {
	overrides := make(map[string][]string)
	if m == nil || m.bindings == nil {
		return overrides
	}
	for _, action := range actionOrder {
		current := m.bindings[action]
		if slices.Equal(current, defaultBindings[action]) {
			continue
		}
		keys := make([]string, len(current))
		copy(keys, current)
		overrides[string(action)] = keys
	}
	return overrides
}

// Actions returns every known action sorted by name, including disabled ones.
func (m *Map) Actions() []Action {
	actions := make([]Action, len(actionOrder))
	copy(actions, actionOrder)
	slices.Sort(actions)
	return actions
}

// Lookup returns the action with the given name.
func Lookup(name string) (Action, bool) {
	action, ok := actionSet[name]
	return action, ok
}

// Name returns the name of action, or "" when action is not known.
func Name(action Action) string {
	if _, ok := actionSet[string(action)]; !ok {
		return ""
	}
	return string(action)
}

func newMap(bindings map[Action][]string) *Map {
	m := &Map{
		bindings: cloneBindings(bindings),
		index:    make(map[string]Action, len(actionOrder)),
	}
	for _, action := range actionOrder {
		for _, key := range m.bindings[action] {
			if _, exists := m.index[key]; !exists {
				m.index[key] = action
			}
		}
	}
	return m
}

func cloneBindings(source map[Action][]string) map[Action][]string {
	clone := make(map[Action][]string, len(source))
	for action, keys := range source {
		clone[action] = append([]string(nil), keys...)
	}
	return clone
}

// parseKey normalizes one binding and reports unknown syntax. It intentionally mirrors the
// names Bubble Tea prints in tea.KeyPressMsg.String().
func parseKey(raw string) (string, error) {
	if raw == " " {
		return "space", nil
	}
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", errors.New("empty key")
	}
	var ctrl, alt, shift bool
	rest := key
	for {
		lower := strings.ToLower(rest)
		var (
			modifier string
			width    int
		)
		switch {
		case strings.HasPrefix(lower, "ctrl+"):
			modifier, width = "ctrl", len("ctrl+")
		case strings.HasPrefix(lower, "alt+"):
			modifier, width = "alt", len("alt+")
		case strings.HasPrefix(lower, "shift+"):
			modifier, width = "shift", len("shift+")
		default:
			goto parsed
		}
		switch modifier {
		case "ctrl":
			if ctrl {
				return "", fmt.Errorf("duplicate modifier %q", modifier)
			}
			ctrl = true
		case "alt":
			if alt {
				return "", fmt.Errorf("duplicate modifier %q", modifier)
			}
			alt = true
		case "shift":
			if shift {
				return "", fmt.Errorf("duplicate modifier %q", modifier)
			}
			shift = true
		}
		rest = rest[width:]
		if rest == "" {
			return "", errors.New("modifier without a key")
		}
	}

parsed:
	var name string
	if alias, ok := punctuationAliases[strings.ToLower(rest)]; ok {
		rest = alias
	}
	if lower := strings.ToLower(rest); namedKeys[lower] {
		name = lower
	} else if utf8.RuneCountInString(rest) == 1 {
		r, _ := utf8.DecodeRuneInString(rest)
		switch {
		case r == ' ':
			name = "space"
		case ctrl || alt:
			// Bubble Tea prints modifier combinations from the base code (ctrl+shift+c,
			// not ctrl+shift+C), so punctuation and letters are normalized to lower case.
			name = string(unicode.ToLower(r))
		case shift && unicode.IsLetter(r):
			// Shift+letter arrives as the shifted text (N, not shift+n).
			name = string(unicode.ToUpper(r))
		default:
			name = string(r)
		}
	} else {
		return "", fmt.Errorf("unknown key %q", rest)
	}

	var builder strings.Builder
	if ctrl {
		builder.WriteString("ctrl+")
	}
	if alt {
		builder.WriteString("alt+")
	}
	if shift {
		builder.WriteString("shift+")
	}
	builder.WriteString(name)
	return builder.String(), nil
}

type invalidError struct {
	problems []string
}

func (e *invalidError) Error() string {
	return "keymap: " + strings.Join(e.problems, "; ")
}
