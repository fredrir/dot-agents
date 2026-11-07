package app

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

	actionHandlers = map[keymap.Action]func(*Model) tea.Cmd{}
	overlayHandlers = map[string]func(*Model, overlay.Event) tea.Cmd{}
	pickHandlers = map[string]func(*Model, palette.Item) tea.Cmd{}
	commandHandlers = map[string]func(*Model) tea.Cmd{}
	msgHandlers = map[reflect.Type]func(*Model, tea.Msg) tea.Cmd{}
	featureCommands []palette.Item
)

var featureEventHook func(*Model, agent.Event) tea.Cmd

var featureTeamHook func(*Model, []client.TeamUpdate) tea.Cmd

var featureModeHook func(*Model, Mode) tea.Cmd

var statusHooks []func(*Model) (left, right string)

func registerEventHook(fn func(*Model, agent.Event) tea.Cmd) {
	if fn == nil {
		panic("app: registerEventHook: nil handler")
	}
	if featureEventHook != nil {
		panic("app: registerEventHook: already registered")
	}
	featureEventHook = fn
}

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

func registerModeHook(fn func(*Model, Mode) tea.Cmd) {
	if fn == nil {
		panic("app: registerModeHook: nil handler")
	}
	if featureModeHook != nil {
		panic("app: registerModeHook: already registered")
	}
	featureModeHook = fn
}

func registerTeamHook(fn func(*Model, []client.TeamUpdate) tea.Cmd) {
	if fn == nil {
		panic("app: registerTeamHook: nil handler")
	}
	if featureTeamHook != nil {
		panic("app: registerTeamHook: already registered")
	}
	featureTeamHook = fn
}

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

func registerCommands(items ...palette.Item) {
	registryMu.Lock()
	defer registryMu.Unlock()
	featureCommands = append(featureCommands, items...)
}

func registerCommand(item palette.Item, fn func(*Model) tea.Cmd) {
	if item.Value == "" {
		panic("app: registerCommand: empty value")
	}
	if fn == nil {
		panic(fmt.Sprintf("app: registerCommand: nil handler for %q", item.Value))
	}
	registerCommands(item)
	registerCommandHandler(item.Value, fn)
}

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
