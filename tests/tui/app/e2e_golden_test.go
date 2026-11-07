package app_test

// Golden composition tests for the TUI shell. The frames are ANSI-stripped and
// normalized by the e2e harness; see e2e_harness_test.go for the policy.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func TestE2EGoldenWelcome(t *testing.T) {
	t.Run("unconfigured", func(t *testing.T) {
		h := e2eNew(t, e2eOptions{Dark: e2eBool(true)})
		h.Size(100, 24)
		status := h.Model.WelcomeStatus()
		require.False(t, status.Configured)
		require.Contains(t, status.Problem, "no provider or model")

		body := e2eWelcomeLines(h)
		require.LessOrEqual(t, len(body), 3, "the welcome body is at most three lines: %q", body)
		require.Contains(t, strings.Join(body, "\n"), "No model configured")
		require.Contains(t, strings.Join(body, "\n"), "ctrl+, set up a model   ? help")
		require.NotContains(t, h.View(), "starting")
		h.Golden("welcome-unconfigured")
	})

	t.Run("configured", func(t *testing.T) {
		h := e2eNew(t, e2eOptions{
			Catalog: e2eCatalog(), Model: "p/m", Thinking: "high", Dark: e2eBool(true),
		})
		h.Size(100, 24)
		status := h.Model.WelcomeStatus()
		require.True(t, status.Configured)
		require.Equal(t, "GPT", status.Model)
		require.Equal(t, "p", status.Provider)
		require.Equal(t, "high", status.Thinking)
		require.Equal(t, 1, status.Providers)
		require.Equal(t, 1, status.Models)
		// A configured shell without a session is honestly "opening"; the
		// golden pins that composition rather than pretending a session exists.
		require.True(t, status.Working)

		body := e2eWelcomeLines(h)
		require.LessOrEqual(t, len(body), 3, "the welcome body is at most three lines: %q", body)
		require.Contains(t, strings.Join(body, "\n"), "opening session")
		require.Contains(t, strings.Join(body, "\n"), "esc cancel   ? help")
		require.NotContains(t, h.View(), "Controls")
		h.Golden("welcome-configured")
	})
}

// e2eWelcomeLines returns the non-blank rows inside the body region, which is
// where the welcome screen draws on an empty root feed.
func e2eWelcomeLines(h *e2eHarness) []string {
	h.t.Helper()
	area := h.Model.Layout().Body
	lines := h.Lines()
	out := make([]string, 0, area.Dy())
	for y := area.Min.Y; y < area.Max.Y && y < len(lines); y++ {
		if strings.TrimSpace(lines[y]) != "" {
			out = append(out, lines[y])
		}
	}
	return out
}

func e2eTranscriptOptions(dark bool) e2eOptions {
	display := prefs.Defaults()
	display.Thinking = true
	display.Tools = true
	display.Notifications = true
	return e2eOptions{
		Catalog: e2eCatalog(), Model: "p/m", Thinking: "high",
		Display: &display, Dark: e2eBool(dark),
		Usage: llm.Usage{Input: 1200, Output: 300},
	}
}

func TestE2EGoldenTranscriptLightAndDark(t *testing.T) {
	dark := e2eNew(t, e2eTranscriptOptions(true))
	dark.Size(100, 60)
	dark.SeedTranscript()
	dark.Golden("transcript-dark")

	light := e2eNew(t, e2eTranscriptOptions(false))
	light.Size(100, 60)
	light.SeedTranscript()
	light.Golden("transcript-light")

	// The stripped compositions describe the same layout; the raw frames must
	// still carry different palettes, otherwise the light/dark runs would be
	// vacuous.
	require.Equal(t, dark.Normalize(dark.RawView()), light.Normalize(light.RawView()),
		"light and dark share the same text composition")
	require.NotEqual(t, dark.RawView(), light.RawView(),
		"light and dark must render different ANSI palettes")
}

// e2eDialogScenario describes one dialog for the golden and focus tests.
type e2eDialogScenario struct {
	name       string
	title      string
	opts       e2eOptions
	open       func(h *e2eHarness)
	marker     string
	input      bool
	cursor     bool
	needsEmpty bool // prefix key: only opens while the composer is empty
	escapes    int  // esc presses needed to close; 0 means one
}

func e2eDialogScenarios(t *testing.T) []e2eDialogScenario {
	t.Helper()
	configured := e2eOptions{Catalog: e2eCatalog(), Model: "p/m", Thinking: "high"}
	unconfigured := e2eOptions{}
	sessions := e2eOptions{Store: e2eSeedSessions(t), Catalog: e2eCatalog(), Model: "p/m"}

	return []e2eDialogScenario{
		{
			name: "dialogs/command-palette", title: "commands", opts: configured, input: true, cursor: true, marker: "› ",
			open: func(h *e2eHarness) {
				h.Key("ctrl+k")
				h.Type("help")
			},
		},
		{
			name: "dialogs/help", title: "help", opts: configured, needsEmpty: true,
			open: func(h *e2eHarness) { h.Key("?") },
		},
		{
			name: "dialogs/search", title: "search", opts: configured, input: true, cursor: true,
			open: func(h *e2eHarness) {
				h.Model.AppendBlock(&transcript.Prose{Text: "alpha beta alpha"})
				h.Model.AppendBlock(&transcript.User{Text: "gamma alpha"})
				h.Key("ctrl+f")
				h.Type("alpha")
			},
		},
		{
			name: "dialogs/history", title: "history", opts: configured, input: true, cursor: true, marker: "▸ ",
			open: func(h *e2eHarness) {
				h.Model.Remember("first prompt")
				h.Model.Remember("second prompt")
				h.Model.Remember("third prompt")
				h.Key("ctrl+r")
				h.Type("sec")
			},
		},
		{
			name: "dialogs/settings", title: "Settings", opts: configured, marker: "› ",
			open: func(h *e2eHarness) {
				h.Key("ctrl+,")
				h.Key("down")
			},
		},
		{
			name: "dialogs/onboarding", title: "Model setup", opts: unconfigured, input: true, cursor: true,
			escapes: 2, // provider field -> intro page -> close
			open: func(h *e2eHarness) {
				h.Key("ctrl+,")
				h.Key("enter") // intro page -> provider field, which owns the caret
			},
		},
		{
			name: "dialogs/sessions", title: "Sessions", opts: sessions, marker: "› ",
			open: func(h *e2eHarness) {
				// Drive the live binding: the default moved off ctrl+s (flow
				// control) and users can remap it.
				key := h.Model.KeyHint(keymap.Sessions)
				require.NotEmpty(t, key, "sessions has no keybinding")
				h.Drain(h.Key(key))
				h.Key("down")
			},
		},
		{
			name: "dialogs/permissions", title: "Permission needed", opts: configured, needsEmpty: true,
			open: func(h *e2eHarness) {
				// Without a live session the approval queue only runs when a
				// decider is installed; this is the same seam a session uses.
				h.Model.SetPermissionDecider(func(string, agent.Decision) {})
				request := agent.ApprovalRequest{
					CallID: "call-1", Tool: "edit", Label: "internal/tui/app/view.go",
					Class:   agent.ToolClassMutating,
					Preview: "edit internal/tui/app/view.go\n- old line\n+ new line",
				}
				_ = h.Model.FeatureEvent(agent.Event{
					Kind: agent.EventApprovalRequested, Approval: &request,
				})
			},
		},
		{
			name: "dialogs/rewind", title: "Rewind", opts: configured, marker: "▸ ",
			open: func(h *e2eHarness) {
				targets := []app.RewindTarget{
					{
						Index: 1, Keep: 4, Kind: "checkpoint", Tool: "edit", Path: "a.go",
						At: time.Unix(1_700_000_000, 0), Preview: "edit a.go",
					},
					{
						Index: 0, Keep: 2, Kind: "checkpoint", Tool: "write", Path: "b.go",
						At: time.Unix(1_699_999_000, 0), Preview: "write b.go",
					},
					{Index: -1, Keep: 0, Kind: "message", Preview: "before the refactor"},
				}
				h.Model.OpenRewind(targets, func(app.RewindTarget, app.RewindMode) tea.Cmd { return nil })
				h.Key("down")
			},
		},
		{
			name: "dialogs/output", title: "bash go test ./...", opts: configured,
			open: func(h *e2eHarness) {
				h.Model.AppendBlock(&transcript.Tool{
					Name: "bash", Label: "go test ./...", Summary: "failed", Failed: true,
					Output: "ok   ./internal/tui/app\nFAIL ./internal/tui/find\n--- FAIL: TestSearch (0.02s)",
				})
				h.Key("ctrl+x")
			},
		},
		{
			name: "dialogs/agents", title: "Agents", opts: configured, marker: "▸ ",
			open: func(h *e2eHarness) {
				h.SeedAgents()
				h.Key("ctrl+g")
				h.Key("down")
			},
		},
		{
			name: "dialogs/timeline", title: "Timeline", opts: configured,
			open: func(h *e2eHarness) {
				h.SeedTimeline()
				h.Key("ctrl+y")
			},
		},
	}
}

func TestE2EGoldenDialogs(t *testing.T) {
	for _, scenario := range e2eDialogScenarios(t) {
		t.Run(scenario.name, func(t *testing.T) {
			h := e2eNew(t, scenario.opts)
			scenario.open(h)
			h.RequireModal(scenario.title)
			h.RequireFrameShape()
			h.Golden(scenario.name)
		})
	}
}

func TestE2EGoldenNarrow(t *testing.T) {
	t.Run("welcome-24x8", func(t *testing.T) {
		h := e2eNew(t, e2eOptions{Dark: e2eBool(true)})
		h.Size(24, 8)
		h.Golden("narrow/welcome-24x8")
	})

	for _, size := range []struct {
		name   string
		width  int
		height int
	}{
		{"transcript-40x10", 40, 10},
		{"transcript-24x8", 24, 8},
	} {
		t.Run(size.name, func(t *testing.T) {
			h := e2eNew(t, e2eTranscriptOptions(true))
			h.Size(size.width, size.height)
			h.SeedTranscript()
			h.Golden("narrow/" + size.name)
		})
	}
}

// TestE2ENarrowDialogs renders every dialog on narrow and short terminals.
// Dialog features must exist; a missing one fails in RequireModal.
func TestE2ENarrowDialogs(t *testing.T) {
	for _, scenario := range e2eDialogScenarios(t) {
		for _, size := range []struct {
			name   string
			width  int
			height int
		}{
			{"40x10", 40, 10},
			{"24x8", 24, 8},
		} {
			t.Run(scenario.name+"/"+size.name, func(t *testing.T) {
				h := e2eNew(t, scenario.opts)
				h.Size(size.width, size.height)
				scenario.open(h)
				h.RequireModal(scenario.title)
				h.RequireFrameShape()
				// Rendering a second frame must be stable (geometry is cached in
				// the modal for click translation).
				first := h.View()
				h.Model.View()
				require.Equal(t, first, h.View())
			})
		}
	}
}

// TestE2EShortTerminals covers very short heights where optional chrome rows
// disappear. Nothing may panic and every frame keeps its row budget.
func TestE2EShortTerminals(t *testing.T) {
	for _, size := range []struct{ width, height int }{
		{100, 6}, {60, 5}, {40, 4}, {24, 3}, {10, 2}, {1, 1},
	} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			h := e2eNew(t, e2eTranscriptOptions(true))
			h.Size(size.width, size.height)
			h.SeedTranscript()
			lines := h.Lines()
			require.Len(t, lines, size.height)
			for _, line := range lines {
				require.LessOrEqual(t, xansi.StringWidth(line), size.width)
			}
		})
	}
}
