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

type Action string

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

var actionOrder = []Action{
	Send, Queue, QueueRecall, Newline, Cancel, Quit, Clear, Help, Commands, Palette, DismissIssue, ThinkingLevel,
	History, Search, SearchNext,
	SearchPrev, ToggleThinking, ToggleTools, Expand, Output, Agents, Timeline, Mode, Plan,
	Rewind, Sessions, Export, Preferences, ScrollUp, ScrollDown, PageUp, PageDown, Bottom,
	Back, QueueEdit, Retry, Attach, Shell, Editor, Complete, Copy, Interrupt,
}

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

var punctuationAliases = map[string]string{
	"comma": ",",
}

type Map struct {
	bindings map[Action][]string
	index    map[string]Action
}

func Default() *Map { return newMap(defaultBindings) }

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

func (m *Map) Hint(action Action) string {
	keys := m.Keys(action)
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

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

func (m *Map) Actions() []Action {
	actions := make([]Action, len(actionOrder))
	copy(actions, actionOrder)
	slices.Sort(actions)
	return actions
}

func Lookup(name string) (Action, bool) {
	action, ok := actionSet[name]
	return action, ok
}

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
			name = string(unicode.ToLower(r))
		case shift && unicode.IsLetter(r):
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
