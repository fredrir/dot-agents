package app

// Extension seams.
//
// Phase B and C features live in their own files in this package and register
// themselves from init(), so adding a dialog never requires editing app.go,
// keys.go or commands.go. Every registry is consulted after the phase A
// built-ins and before the placeholder stubs, which is what lets a feature
// replace a stub (for example keymap.Preferences) without touching this file.
//
// Registration happens once, from init() functions or the test setup, and
// duplicate registrations panic so two parallel features cannot silently
// shadow each other.

import (
	"fmt"
	"reflect"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

var (
	registryMu sync.RWMutex

	// actionHandlers handles keymap actions the core shell does not implement.
	actionHandlers = map[keymap.Action]func(*Model) tea.Cmd{}
	// overlayHandlers handles overlay.Event kinds emitted by dialogs.
	overlayHandlers = map[string]func(*Model, overlay.Event) tea.Cmd{}
	// pickHandlers handles palette selections by picker kind ("model", "agent", ...).
	pickHandlers = map[string]func(*Model, palette.Item) tea.Cmd{}
	// commandHandlers runs slash commands by value.
	commandHandlers = map[string]func(*Model) tea.Cmd{}
	// msgHandlers handles feature specific messages by concrete type.
	msgHandlers = map[reflect.Type]func(*Model, tea.Msg) tea.Cmd{}
	// featureCommands lists palette items contributed by features, in order.
	featureCommands []palette.Item
)

// featureEventHook observes agent events after the shell handled them.
var featureEventHook func(*Model, agent.Event) tea.Cmd

// featureTeamHook observes roster updates after they are applied.
var featureTeamHook func(*Model, []client.TeamUpdate) tea.Cmd

// featureModeHook propagates execution mode changes to the agent (phase C).
var featureModeHook func(*Model, Mode) tea.Cmd

// statusHooks extend the footer with feature status. Left is appended after
// the model label, right is added to the right hand parts.
var statusHooks []func(*Model) (left, right string)

// registerEventHook installs the feature event observer. Phase B uses it for
// approval requests, unread counts and richer timeline entries.
func registerEventHook(fn func(*Model, agent.Event) tea.Cmd) {
	if fn == nil {
		panic("app: registerEventHook: nil handler")
	}
	if featureEventHook != nil {
		panic("app: registerEventHook: already registered")
	}
	featureEventHook = fn
}

// registerStatus adds a footer status source. Multiple features can register;
// returned strings are already styled and may be empty.
func registerStatus(fn func(*Model) (left, right string)) {
	if fn == nil {
		panic("app: registerStatus: nil handler")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	statusHooks = append(statusHooks, fn)
}

func featureStatus() []func(*Model) (left, right string) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return append([]func(*Model) (left, right string)(nil), statusHooks...)
}

// registerModeHook installs the execution-mode observer. Phase C propagates
// normal/plan/auto to the running agent here.
func registerModeHook(fn func(*Model, Mode) tea.Cmd) {
	if fn == nil {
		panic("app: registerModeHook: nil handler")
	}
	if featureModeHook != nil {
		panic("app: registerModeHook: already registered")
	}
	featureModeHook = fn
}

// registerTeamHook installs the feature roster observer.
func registerTeamHook(fn func(*Model, []client.TeamUpdate) tea.Cmd) {
	if fn == nil {
		panic("app: registerTeamHook: nil handler")
	}
	if featureTeamHook != nil {
		panic("app: registerTeamHook: already registered")
	}
	featureTeamHook = fn
}

// registerAction binds a keymap action to a feature handler.
//
//	func init() { registerAction(keymap.Help, func(m *Model) tea.Cmd { return m.openHelp() }) }
func registerAction(action keymap.Action, fn func(*Model) tea.Cmd) {
	if keymap.Name(action) == "" {
		panic(fmt.Sprintf("app: registerAction: unknown action %q", action))
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerAction: nil handler for %q", action))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := actionHandlers[action]; exists {
		panic(fmt.Sprintf("app: registerAction: %q already registered", action))
	}
	actionHandlers[action] = fn
}

// registerOverlay binds an overlay.Event kind to a handler. "close", "pick",
// "toast" and "retry" are reserved for the shell.
//
//	func init() {
//		registerOverlay("settings-save", func(m *Model, e overlay.Event) tea.Cmd {
//			return m.applySettings(e.Data)
//		})
//	}
func registerOverlay(kind string, fn func(*Model, overlay.Event) tea.Cmd) {
	if kind == "" || kind == "close" || kind == "pick" || kind == "toast" || kind == "retry" {
		panic(fmt.Sprintf("app: registerOverlay: reserved event kind %q", kind))
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerOverlay: nil handler for %q", kind))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := overlayHandlers[kind]; exists {
		panic(fmt.Sprintf("app: registerOverlay: %q already registered", kind))
	}
	overlayHandlers[kind] = fn
}

// registerPick binds a palette picker kind to a handler. The core kinds
// "command", "model", "thinking", "agent" and "resume" are always handled
// first, so features should introduce new kinds.
func registerPick(kind string, fn func(*Model, palette.Item) tea.Cmd) {
	switch kind {
	case "", pickCommand, pickModel, pickThinking, pickAgent, pickResume:
		panic(fmt.Sprintf("app: registerPick: reserved picker kind %q", kind))
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerPick: nil handler for %q", kind))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := pickHandlers[kind]; exists {
		panic(fmt.Sprintf("app: registerPick: %q already registered", kind))
	}
	pickHandlers[kind] = fn
}

// registerCommands adds palette items. Items whose Value is already present
// (from the core list or an earlier feature) are skipped, which is how a
// feature replaces a stub command. Pair it with registerCommand to run it.
func registerCommands(items ...palette.Item) {
	registryMu.Lock()
	defer registryMu.Unlock()
	featureCommands = append(featureCommands, items...)
}

// registerCommand adds a palette item and the handler that runs it.
//
//	func init() {
//		registerCommand(palette.Item{Title: "/settings", Value: "settings"},
//			func(m *Model) tea.Cmd { return m.openSettings() })
//	}
func registerCommand(item palette.Item, fn func(*Model) tea.Cmd) {
	if item.Value == "" {
		panic("app: registerCommand: empty value")
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerCommand: nil handler for %q", item.Value))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := commandHandlers[item.Value]; exists {
		panic(fmt.Sprintf("app: registerCommand: %q already registered", item.Value))
	}
	commandHandlers[item.Value] = fn
	featureCommands = append(featureCommands, item)
}

// registerCommandHandler runs an already listed command (from registerCommands)
// by value.
func registerCommandHandler(value string, fn func(*Model) tea.Cmd) {
	if value == "" {
		panic("app: registerCommandHandler: empty value")
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerCommandHandler: nil handler for %q", value))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := commandHandlers[value]; exists {
		panic(fmt.Sprintf("app: registerCommandHandler: %q already registered", value))
	}
	commandHandlers[value] = fn
}

// registerMessage handles feature messages by type.
//
//	type settingsLoadedMsg struct{ file config.File }
//	func init() {
//		registerMessage(func(m *Model, msg settingsLoadedMsg) tea.Cmd { return m.settingsLoaded(msg) })
//	}
//
// T must be a concrete type (not an interface), because dispatch matches the
// dynamic type of the message.
func registerMessage[T any](fn func(*Model, T) tea.Cmd) {
	typ := reflect.TypeOf((*T)(nil)).Elem()
	if typ.Kind() == reflect.Interface {
		panic(fmt.Sprintf("app: registerMessage: %s is an interface", typ))
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerMessage: nil handler for %s", typ))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := msgHandlers[typ]; exists {
		panic(fmt.Sprintf("app: registerMessage: %s already registered", typ))
	}
	msgHandlers[typ] = func(m *Model, msg tea.Msg) tea.Cmd {
		typed, ok := msg.(T)
		if !ok {
			return nil
		}
		return fn(m, typed)
	}
}

func actionHandler(action keymap.Action) func(*Model) tea.Cmd {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return actionHandlers[action]
}

func overlayHandler(kind string) func(*Model, overlay.Event) tea.Cmd {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return overlayHandlers[kind]
}

func pickHandler(kind string) func(*Model, palette.Item) tea.Cmd {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return pickHandlers[kind]
}

func commandHandler(value string) func(*Model) tea.Cmd {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return commandHandlers[value]
}

// dispatchMessage runs a registered feature handler for msg.
func (m *Model) dispatchMessage(msg tea.Msg) (tea.Cmd, bool) {
	if msg == nil {
		return nil, false
	}
	typ := reflect.TypeOf(msg)
	registryMu.RLock()
	handler := msgHandlers[typ]
	registryMu.RUnlock()
	if handler == nil {
		return nil, false
	}
	return handler(m, msg), true
}

func registeredCommands() []palette.Item {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return append([]palette.Item(nil), featureCommands...)
}
