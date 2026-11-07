# TUI

`dot-agents` renders a Bubble Tea v2 program from `internal/tui/app`. The app owns state and wiring; render packages are independent and can be tested without a terminal or kernel. The same frame code is used by the standalone binary and by extension/embedding tests.

## Layers

| Layer        | Responsibility                                                                                                                                |
| ------------ | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `app`        | Model/update/render, session wiring, feature registries, dialogs, layout, key dispatch, issues, notifications                                 |
| `ui`         | Cell-canvas frame, rectangles, line drawing, layer compositing (lipgloss/ultraviolet)                                                         |
| `overlay`    | Modal contract, placement kind, geometry-independent `Env`, events and cursor                                                                 |
| `transcript` | Feed (messages/deltas → blocks), virtualized viewport, tool/diff/thinking/prose blocks                                                        |
| `input`      | Composer: textarea, paste, undo/redo, drafts, history, completion, attachments, shell prefix, queue hold/recall, queued edit, external editor |
| `markdown`   | Committed and streaming Markdown rendering, bounded document cache                                                                            |
| `output`     | Full-screen lazy tool-output viewer with search, copy and line numbers                                                                        |
| `agentsview` | Agent overview and chronological timeline, both virtualized                                                                                   |
| `sessions`   | Conversation browser: filter/search/page/rename                                                                                               |
| `export`     | Markdown, plain text and standalone HTML serialization                                                                                        |
| `find`       | Rendered-line search, spans and highlighting                                                                                                  |
| app/findall  | `/find` global FTS5 search dialog with grouped conversations and filters                                                                      |
| `diff`       | Unified-diff parser/renderer and preview                                                                                                      |
| `prefs`      | `display.json` model, validation, atomic save                                                                                                 |
| `keymap`     | Configurable action → key map and key parser                                                                                                  |
| `theme`      | Palettes, color profiles, accessibility and NO_COLOR behavior                                                                                 |
| `notify`     | Terminal bell/OSC and desktop notifier abstraction, rate limiting, sanitizing                                                                 |

## Layout

The screen is one centered reading column. Width is `readingWidth(preferred, terminal)`: preferred 0 means 108 cells, otherwise 60–200, clamped to the terminal. Rows are allocated bottom-up so the composer and footer survive short terminals.

| Row             | When                                                                                  |
| --------------- | ------------------------------------------------------------------------------------- |
| Body            | Always; welcome screen when the root feed is empty, otherwise the transcript          |
| Failures/issues | While dismissible issues exist, up to three rows                                      |
| Activity        | Terminal height ≥ 10; spinner, current tool, toast, queue/completion hint             |
| Top rule        | Terminal height ≥ 8; recipient, status, queue depth                                   |
| Composer        | Always when height allows; dynamically grows to 10 rows                               |
| Bottom rule     | Terminal height ≥ 6; contextual keys and mode                                         |
| Footer          | Always when height allows; model/thinking, agent, queue, context, notification status |

On very short terminals optional rows disappear in the order shown above; widths below 24 still render without overflowing. The app exposes `Layout()` and `Snapshot()` for tests and embedders.

## Focus and modal contract

The app has one focused modal at the top of a stack. Every message while a modal is open (keys, paste, wheel, clicks) is routed to that modal first. A modal returns `handled=false` only for a global key that should still reach the app (for example `ctrl+c` quit).

| Kind             | Placement                                                               |
| ---------------- | ----------------------------------------------------------------------- |
| `overlay.Center` | Centered box, at most 72 columns; content height is clamped to the body |
| `overlay.Bottom` | Sheet anchored above the composer, at most 14 rows                      |
| `overlay.Full`   | Fills the transcript body; owns its own scrolling                       |

| Contract          | Rule                                                                                                                                   |
| ----------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `Handle(msg)`     | Returns `(event, cmd, handled)`. `handled=true` means the dialog consumed the message; it must not leak typing to the composer         |
| `Render(env)`     | Returns one string per line, each at most `env.Width` cells; `env` contains theme, frame, clock, compact flag and available dimensions |
| `Footer(env)`     | Optional hint line; the shell owns the box chrome                                                                                      |
| `Cursor(env)`     | Caret relative to content, plus shape/color; the shell places it in terminal coordinates                                               |
| `Kind()`          | Selects `Center`, `Bottom` or `Full`                                                                                                   |
| `overlay.Close()` | Dismisses the focused modal; nested dialogs pop one at a time                                                                          |
| Overflow          | If a modal returns more lines than fit, the shell reserves one row for a dim `… N more` cue instead of hiding content behind it        |
| Scrolling         | A modal implementing `Scroll(delta)` receives wheel/pgup/pgdown that the modal declines; the transcript behind it never scrolls        |
| Permission focus  | An approval request does not steal focus from a non-empty composer or another dialog; it is queued and `/permissions` opens it         |
| Mouse             | Click/wheel coordinates are translated to the modal content before `Handle`; a click inside a permission/help dialog is consumed       |

## Rendering pipeline

1. `Update` mutates app state or returns a `tea.Cmd`; `View` calls `render()`.
2. `render` computes the layout, sets the composer width, builds layers, and asks `ui.Frame` to composite them onto a reused cell canvas. The cursor is reported separately.
3. The body draws the welcome screen when the root feed is empty, otherwise `transcript.Viewport.Draw`. The welcome is at most three lines (wordmark, current state, primary action plus help), centered in the body. Configuration errors and warnings are issue-banner rows, not welcome copy; the config path is shown by `/setup`.
4. The feed converts committed messages and live model deltas into blocks. Tool calls become one block per call; live text/thinking blocks are replaced by committed blocks and carry expansion state across the swap.
5. The viewport draws only the visible window. Its position is an anchor (block + line offset), so replacing the blocks slice or inserting history does not move the reader. Following mode sticks to the bottom; scrolling up enters anchored mode; reaching the bottom resumes following.
6. An animation ticker runs only while something is animated and is disabled by reduced motion. Streaming prose is throttled (50 ms); a running tool's body is cached by its render key. The footer context meter appears only near the model limit; the agent compacts older turns into a summary boundary while keeping the full transcript for display, export and rewind.

### Caches and virtualization

| Cache/path                  | Key or strategy                                                                   | Bound                                                                                        |
| --------------------------- | --------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| Viewport block render       | Block identity, width, version, thinking/tools/compact/gap/frame, theme           | `max(4 × height, 64)` entries, O(1) LRU eviction                                             |
| Viewport scroll measurement | Anchor + `minMeasureBudget = 128` blocks per scroll/reveal                        | Prevents deep-history jumps from rendering everything                                        |
| Tool body                   | Version, width, open/compact, theme, tab width, output identity                   | One rendered body per tool, 1 MiB; collapsed diffs parse only the preview prefix             |
| Markdown document           | Text + width + theme/version; bounded hot cache                                   | `SetCacheLimits` controls entries/bytes                                                      |
| Output viewer               | Sanitizes incoming source lines; lazy wrap per source line; visible window only   | Layout cache floor 256 lines and viewport-aware capacity; a 100k open pays one sanitize pass |
| Timeline/overview           | Per-entry line counts and visible-line caches keyed by version/width/filter/theme | Visible rows only; bounded row cache                                                         |
| Search highlighting         | Applied after the raw render, per visible row                                     | Never invalidates raw block cache                                                            |
| Diff                        | Parse + render; collapsed preview parses a prefix                                 | Cached per tool render key                                                                   |

Selection is by block identity, not index, so it survives streaming commits and prepended history. `viewport.Reveal`, `Bottom`, `Home`, `Page` and mouse wheel preserve the documented anchor behavior.

## Themes and accessibility

| Feature          | Behavior                                                                                                                                                                   |
| ---------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Themes           | `auto`, `dark`, `light`; `auto` follows the terminal background reported by Bubble Tea                                                                                     |
| Color profiles   | Truecolor by default when `COLORTERM`/`TERM` do not restrict it; ANSI256 for `*256color`; ANSI for other terminals; monochrome for `NO_COLOR`, `CLICOLOR=0` or `TERM=dumb` |
| `NO_COLOR`       | Presence disables foreground/background colors regardless of value; bold/italic attributes remain                                                                          |
| Contrast         | Canonical palettes and the ANSI/256 variants keep meaningful text at ≥ 4.5:1 against the terminal background and surface/selection backgrounds                             |
| Selection        | Selected rows use a background plus a marker/contrast adjustment, not color alone                                                                                          |
| Compact          | Drops inter-block gaps and shrinks tool previews from 8 to 4 lines; running/failed/interrupted state is never hidden                                                       |
| Reduced motion   | Freezes spinner frames and disables continuous animation                                                                                                                   |
| Screen reader    | Linear, labelled, non-animated presentation with ASCII-safe glyphs and no mouse/alternate screen; `/screen-reader` or `DOT_AGENTS_SCREEN_READER=1`                         |
| Mouse/alt screen | `mouse` and `altScreen` preferences (default on) toggle mouse reporting and the alternate screen; `/mouse` and `/alt-screen`                                               |
| Reading width    | `auto` (108 default, clamped to the terminal) or an explicit 60–200 cells; settings increments of 4                                                                        |
| Notifications    | Terminal bell + one OSC 9 sequence; per-kind rate limit 3 s; done notices are suppressed while focused; desktop commands are package-only and disabled by the app          |
| Untrusted text   | `internal/textsafe` strips escape sequences/control characters before rendering, notifications and documents; SGR is retained only for trusted styled output               |

Themes are rebuilt when the preference changes, when the terminal reports a light/dark background, or when a test supplies a profile. `theme.NewForProfile` is deliberately environment-free for deterministic tests.

## Keymap and preferences

| File                                  | Role                                                                                                                                               |
| ------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<layout.Home>/display.json`          | Runtime display/keys, including `mouse`, `altScreen` and `screenReader`; mode 0600, atomic replace                                                 |
| Lua `display` / `display.keybindings` | Configuration defaults; `display.json` wins wholesale for display fields and per action for keys. Lua `display` does not accept the a11y switches. |
| Lua `keys`                            | Top-level key overrides; wins over `display.keybindings`; an empty list disables an action                                                         |

The settings panel (`ctrl+,` or `/settings`) edits theme, reading width, compact, reduced motion, thinking/tools/notifications, mouse, alternate screen, screen reader, model setup and keybindings. Changes apply immediately and persist to `display.json`; invalid keymaps are rejected as a whole and leave the live map untouched. The live help modal is generated from the active keymap and command registry, so remaps appear without a second table.

Defaults are listed in [the README](../README.md#keybindings). All action defaults, including `ctrl+k` (palette), `alt+x` (dismiss issue) and `shift+tab` (thinking level), are normal keymap entries. `!` and `/` are prefix keys handled by the composer; `esc` is context-sensitive (completion, queued edit, local shell, search, child view, interrupt). `enter` steers a working agent; `alt+enter` holds the composer until settle (or sends immediately when the recipient is idle) and `alt+up` recalls the newest held message.

`DOT_AGENTS_SCREEN_READER=1` forces the screen-reader presentation for one process without writing `display.json`; the app applies it after loading preferences. Lua `display` currently accepts theme, width, compact, reducedMotion, thinking, tools, notifications and keybindings, not `mouse`/`altScreen`/`screenReader`; set those in the settings panel, `display.json`, or the slash commands.

Key syntax follows Bubble Tea's `tea.KeyPressMsg.String()` names: `enter`, `esc`, `tab`, `space`, arrows, `pgup`/`pgdown`, `home`/`end`, `delete`, `backspace`, modifiers in ctrl → alt → shift order, and punctuation aliases such as `ctrl+comma`. Single runes are case-sensitive (`n` and `N` are different bindings). The default map avoids `ctrl+shift+letter` because plain terminals collapse those chords; `alt+letter` is the portable alternative.

## Adding a dialog

Features live in `internal/tui/app` and register from `init()`. Adding a dialog does not require editing `app.go`, `keys.go` or `commands.go`. Duplicate registrations panic so two features cannot silently shadow each other.

| Registry                                                            | Purpose                                                                                         |
| ------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| `registerAction(keymap.Action, func(*Model) tea.Cmd)`               | Bind an action the core shell does not handle                                                   |
| `registerCommand(palette.Item, func(*Model) tea.Cmd)`               | Add a slash command and its handler; merge with built-ins/stubs                                 |
| `registerCommands(items...)`                                        | Add palette items without a handler (rare)                                                      |
| `registerOverlay(kind string, func(*Model, overlay.Event) tea.Cmd)` | Handle a dialog event kind (not `close`, `pick`, `toast`, `retry`)                              |
| `registerPick(kind string, func(*Model, palette.Item) tea.Cmd)`     | Handle a picker kind; core kinds `command`, `model`, `thinking`, `agent`, `resume` are reserved |
| `registerMessage[T](func(*Model, T) tea.Cmd)`                       | Handle a feature message by concrete type                                                       |
| `registerEventHook(func(*Model, agent.Event) tea.Cmd)`              | Observe agent events after the shell handles them                                               |
| `registerTeamHook(func(*Model, []client.TeamUpdate) tea.Cmd)`       | Observe roster updates                                                                          |
| `registerStatus(func(*Model) (left, right string))`                 | Add footer status                                                                               |
| `registerModeHook(func(*Model, Mode) tea.Cmd)`                      | Propagate a mode change                                                                         |
| `registerNotification(func(*Model, Notification) tea.Cmd)`          | Notification transport                                                                          |

Minimal dialog:

```go
type myDialog struct{ /* state */ }

var _ overlay.Modal = (*myDialog)(nil)

func (d *myDialog) Kind() overlay.Kind { return overlay.Center }
func (d *myDialog) Title() string      { return "My dialog" }

func (d *myDialog) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "esc":
			return overlay.Close(), nil, true
		case "enter":
			return overlay.Event{Kind: "my-save", Value: "done"}, nil, true
		}
	}
	return overlay.Event{}, nil, true
}

func (d *myDialog) Render(env overlay.Env) []string { /* <= env.Height lines */ return nil }
func (d *myDialog) Footer(env overlay.Env) string   { return "esc close" }
func (d *myDialog) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

func init() {
	registerCommand(palette.Item{Title: "/mydialog", Value: "mydialog"}, func(m *Model) tea.Cmd {
		return m.pushModal(&myDialog{})
	})
	registerOverlay("my-save", func(m *Model, event overlay.Event) tea.Cmd {
		m.popModal()
		return m.notify("saved "+event.Value, toastInfo)
	})
}
```

For a keybinding, use `registerAction` with an action the core shell does not already handle; registering the same action twice panics.

Rules:

| Rule                                                         | Why                                                                          |
| ------------------------------------------------------------ | ---------------------------------------------------------------------------- |
| Consume every key you do not explicitly return as unhandled  | A focused dialog must never leak typing or paste into the composer           |
| Return `handled=false` only for documented global keys       | Keeps quit/interrupt available                                               |
| Clamp render to `env.Width`/`env.Height`                     | The shell also clamps, but the dialog owns readable layout                   |
| Use `overlay.Cursor` for text fields                         | The shell places the real terminal cursor and hides it elsewhere             |
| Return one event kind and handle it in one `registerOverlay` | Keeps feature wiring local                                                   |
| Do not mutate the transcript from `Render`                   | Render must be side-effect free and may run on every frame                   |
| Keep test seams exported only where needed                   | Existing features expose getters/`OpenX` for tests without starting a kernel |

## Testing and goldens

| Test                           | Command                                                                               |
| ------------------------------ | ------------------------------------------------------------------------------------- |
| All Go tests                   | `go test ./tests/...` (or `bun run test`)                                             |
| App/TUI package tests          | `go test ./tests/tui/...`                                                             |
| Golden composition and dialogs | `go test ./tests/tui/app -run TestE2EGolden`                                          |
| Regenerate goldens             | `E2E_UPDATE_GOLDEN=1 go test ./tests/tui/app -run TestE2EGolden`                      |
| Focus/modal/narrow tests       | `go test ./tests/tui/app -run 'TestE2E'` and `go test ./tests/tui/app -run 'TestFix'` |
| Benchmarks                     | `go test -bench . -benchmem ./tests/bench ./tests/tui/... ./tests/store`              |

The e2e harness in `tests/tui/app/e2e_harness_test.go` drives public app seams only (`New`/`Deps`/`Init`/`Update`/`View`, `AppendBlock`, `Feed`, `AddIssue`, modals, `Snapshot`, `Layout`, `WelcomeStatus`, `SetDisplay`, `KeyHint`). It never starts a kernel or network request. Frames are normalized by stripping ANSI, replacing temp paths and clock values, and tokenizing digit runs before comparing `testdata/golden/*.golden`. Reduced motion keeps spinners static; tests never sleep.

Dialog tests should assert:

| Assertion                                            | Helper                                         |
| ---------------------------------------------------- | ---------------------------------------------- |
| Expected title is focused                            | `RequireModal`                                 |
| Exactly one line per terminal row                    | `RequireFrameShape`                            |
| Cursor is inside the modal for text fields           | `CursorInModal` / `Cursor`                     |
| No content is clipped at narrow/short sizes          | `TestE2ENarrowDialogs`, package overflow tests |
| Background transcript does not receive clicks/typing | focus and mouse tests                          |

## Related docs

- [Architecture](architecture.md)
- [Lua configuration](lua-config.md)
- [Brand and minimal-text rules](brand.md)
- [README](../README.md)
- [Benchmarks](../tests/bench/README.md)
