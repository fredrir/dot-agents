package app_test

// Interaction tests for the TUI shell: resize, streaming, interruption,
// recovery, search, history, viewer, toggles, modes, agents, sessions, rewind
// and remapped keybindings. No live kernel, network, desktop or sleeps.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func TestE2EDialogFocusCapture(t *testing.T) {
	for _, scenario := range e2eDialogScenarios(t) {
		t.Run(scenario.name, func(t *testing.T) {
			h := e2eNew(t, scenario.opts)
			if scenario.needsEmpty {
				// Prefix keys type instead of opening when the composer is
				// non-empty; the draft is planted after the dialog owns focus.
				scenario.open(h)
				h.Model.SetComposer("draft")
			} else {
				h.Model.SetComposer("draft")
				scenario.open(h)
			}
			snapshot := h.RequireModal(scenario.title)
			require.False(t, snapshot.ModalBox.Empty(), "dialog box has no geometry")
			require.False(t, snapshot.ModalContent.Empty(), "dialog content has no geometry")
			if scenario.marker != "" {
				require.Contains(t, h.View(), scenario.marker, "selected row is not visible in the dialog")
			}
			before := h.View()

			// Typing and pasting must be captured by the dialog. The composer
			// keeps its draft in every case.
			h.Paste("leaked paste")
			h.Type("z")
			require.Equal(t, "draft", h.Model.Composer(), "dialog leaked input to the composer")
			require.Equal(t, 1, h.Model.ModalDepth())
			if scenario.input {
				require.NotEqual(t, before, h.View(), "typing did not change the focused input dialog")
			}

			h.Model.View()
			if scenario.cursor {
				require.NotNil(t, h.Cursor(), "dialog owns a text field but rendered no cursor")
				require.True(t, h.CursorInModal(), "cursor is outside the focused dialog")
			} else {
				require.Nil(t, h.Cursor(), "dialog has no text field so the composer cursor must stay hidden")
			}
			escapes := max(scenario.escapes, 1)
			for range escapes {
				h.Key("esc")
			}
			require.Equal(t, 0, h.Model.ModalDepth(), "esc did not close %s", scenario.title)
			h.Type("q")
			require.Equal(t, "draftq", h.Model.Composer(), "focus did not return to the composer")
		})
	}
}

func TestE2EResizeWhileScrolledPreservesTop(t *testing.T) {
	h := e2eNew(t, e2eTranscriptOptions(true))
	h.Size(80, 20)
	for i := range 40 {
		block := &transcript.Prose{Text: fmt.Sprintf("unique block %02d text", i)}
		h.Model.AppendBlock(block)
	}
	h.Model.View()

	for range 8 {
		h.Key("ctrl+up")
	}
	require.False(t, h.Model.Viewport().Following(), "ctrl+up must stop following the tail")
	top, line := h.Model.Viewport().Top()
	require.NotNil(t, top)
	before := h.View()
	body := h.Model.Layout().Body
	require.Equal(t, body.Min.Y, 0)
	require.Contains(t, h.Lines()[body.Min.Y], e2eProseText(top), "scrolled frame starts on the top block")

	h.Size(60, 15)
	afterTop, afterLine := h.Model.Viewport().Top()
	require.Same(t, top, afterTop, "resize moved the anchored top block")
	require.Equal(t, line, afterLine, "resize moved the anchored top line")
	require.Contains(t, h.Lines()[0], e2eProseText(top), "resize lost the top content")
	require.NotEqual(t, before, h.View(), "resize did not re-render")
	require.False(t, h.Model.Viewport().Following())

	h.Key("ctrl+end")
	require.True(t, h.Model.Viewport().Following(), "ctrl+end returns to the tail")
}

func e2eProseText(block transcript.Block) string {
	if prose, ok := block.(*transcript.Prose); ok {
		return prose.Text
	}
	return ""
}

func e2eFindThinking(blocks []transcript.Block, text string) *transcript.Thinking {
	for _, block := range blocks {
		if thinking, ok := block.(*transcript.Thinking); ok && thinking.Text == text {
			return thinking
		}
	}
	return nil
}

func e2eFindTool(blocks []transcript.Block, id string) *transcript.Tool {
	for _, block := range blocks {
		if tool, ok := block.(*transcript.Tool); ok && tool.ID == id {
			return tool
		}
	}
	return nil
}

func TestE2EExpandedThinkingSurvivesStreamingCommitAndResize(t *testing.T) {
	display := prefs.Defaults() // thinking and tools start collapsed
	h := e2eNew(t, e2eOptions{Display: &display, Catalog: e2eCatalog(), Model: "p/m"})
	h.Size(80, 20)

	const reasoning = "streamed reasoning that stays visible"
	h.Model.Feed().Thinking(0, reasoning)
	h.Model.View()
	live := e2eFindThinking(h.Model.Feed().Blocks(), reasoning)
	require.NotNil(t, live)
	require.True(t, live.Streaming)
	h.Model.Viewport().Select(live)
	h.ClickBlock(live)
	require.NotNil(t, live.Open)
	require.True(t, *live.Open, "clicking a thinking row expands it")

	h.Model.Feed().Commit(llm.Message{
		Role:  llm.RoleAssistant,
		Parts: []llm.Part{{Kind: llm.PartThinking, Text: reasoning}, {Kind: llm.PartText, Text: "answer"}},
	})
	h.Model.View()
	committed := e2eFindThinking(h.Model.Feed().Blocks(), reasoning)
	require.NotNil(t, committed)
	require.NotSame(t, live, committed)
	require.NotNil(t, committed.Open, "the expand override must survive the commit")
	require.True(t, *committed.Open)
	require.Same(t, committed, h.Model.Viewport().Selected(), "selection must follow the committed replacement")
	require.Contains(t, h.View(), reasoning)

	h.Size(60, 14)
	require.Contains(t, h.View(), reasoning, "expanded thinking collapsed on resize")
	require.NotContains(t, h.View(), "▸ thinking")

	h.ClickBlock(committed)
	require.NotNil(t, committed.Open)
	require.False(t, *committed.Open, "a second click collapses the block again")
}

func TestE2EExpandedToolSurvivesResultAndResize(t *testing.T) {
	display := prefs.Defaults()
	h := e2eNew(t, e2eOptions{Display: &display, Catalog: e2eCatalog(), Model: "p/m"})
	h.Size(90, 24)

	call := llm.Part{Kind: llm.PartToolCall, ID: "call-1", Name: "bash", Label: "make huge"}
	h.Model.Feed().ToolCall(0, call)
	h.Model.View()
	live := e2eFindTool(h.Model.Feed().Blocks(), "call-1")
	require.NotNil(t, live)
	require.True(t, live.Running)
	h.ClickBlock(live)
	require.NotNil(t, live.Open)
	require.True(t, *live.Open)

	h.Model.Feed().Commit(llm.Message{Role: llm.RoleAssistant, Parts: []llm.Part{call}})
	h.Model.View()
	tool := e2eFindTool(h.Model.Feed().Blocks(), "call-1")
	require.NotNil(t, tool)
	require.NotSame(t, live, tool)
	require.NotNil(t, tool.Open, "the streamed expand override must survive the commit")
	require.True(t, *tool.Open)
	require.True(t, tool.Running)

	output := strings.Join([]string{
		"line one", "line two", "line three", "line four", "line five",
	}, "\n")
	h.Model.Feed().Commit(llm.ToolResult(call, output, "done", false))
	h.Model.View()
	require.Same(t, tool, e2eFindTool(h.Model.Feed().Blocks(), "call-1"), "the tool block survives its result")
	require.False(t, tool.Running)
	require.NotNil(t, tool.Open, "expand override survives Finish")
	require.True(t, *tool.Open)
	require.Contains(t, h.View(), "line five")

	h.Size(70, 16)
	require.Contains(t, h.View(), "line five", "expanded tool collapsed on resize")
}

func TestE2EStreamingWithHugeToolKeepsComposerResponsive(t *testing.T) {
	h := e2eNew(t, e2eTranscriptOptions(true))
	h.Size(100, 24)
	lines := make([]string, 0, 10000)
	for i := range 10000 {
		lines = append(lines, fmt.Sprintf("tool output line %05d", i))
	}
	h.Model.AppendBlock(&transcript.Tool{
		Name: "bash", Label: "huge log", Running: true,
		Output: strings.Join(lines, "\n"),
	})
	h.Model.View()

	const typed = "abcdefghijklmnopqrstuvwxyz0123456789"
	start := time.Now()
	for i, r := range typed {
		h.Model.Feed().Text(0, "stream chunk ")
		_, _ = h.Model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		h.Model.View()
		if i == 10 {
			h.Size(90, 20)
		}
	}
	elapsed := time.Since(start)
	require.Equal(t, typed, h.Model.Composer(), "typing during streaming must reach the composer")
	require.Less(t, elapsed, 2*time.Second,
		"typing 36 keys during a 10k-line tool took %s (budget 2s)", elapsed)
}

func TestE2EInterruptionMarksTurnAndNeutralizesTool(t *testing.T) {
	h := e2eNew(t, e2eTranscriptOptions(true))
	h.Size(100, 30)

	call := llm.Part{Kind: llm.PartToolCall, ID: "call-abort", Name: "bash", Label: "long job"}
	h.Model.Feed().ToolCall(0, call)
	h.Model.Feed().Commit(llm.Message{
		Role: llm.RoleAssistant, StopReason: llm.StopAborted,
		Parts: []llm.Part{
			{Kind: llm.PartText, Text: "half an answer"},
			call,
		},
	})
	tool := e2eFindTool(h.Model.Feed().Blocks(), "call-abort")
	require.NotNil(t, tool)
	require.True(t, tool.Running)
	tool.Output = "partial output"
	h.Model.Feed().Settle()
	h.Model.View()

	require.Contains(t, h.View(), "interrupted", "aborted turns leave a marker")
	require.False(t, tool.Running, "settle stops the running tool")
	require.False(t, tool.Animated())
	require.True(t, tool.Failed)
	require.Equal(t, "aborted", tool.Summary)
	require.Contains(t, h.View(), "⏸ interrupted", "an abort is neutral, not a failure")
	require.NotContains(t, h.View(), "✗ failed")
	require.Contains(t, h.View(), "partial output")
}

func TestE2EIssueRetryDismissAndPersistence(t *testing.T) {
	h := e2eNew(t, e2eTranscriptOptions(true))
	h.Size(100, 24)

	retries := 0
	id := h.Model.AddIssue(app.IssueError, "connection reset", "retryable detail", true, func() tea.Cmd {
		retries++
		return nil
	})
	h.Model.View()
	require.Contains(t, h.View(), "connection reset")

	h.Key("alt+r")
	require.Equal(t, 1, retries, "alt+r runs the stored retry")
	require.Len(t, h.Model.Issues(), 1, "a failed retry keeps the issue")

	h.Size(40, 10)
	h.Model.Feed().Text(0, "streaming while a failure is visible")
	h.Model.View()
	require.Contains(t, h.View(), "connection reset", "failures survive resize and streaming")
	require.Len(t, h.Model.Issues(), 1)

	h.Key(h.Model.KeyHint(keymap.DismissIssue))
	require.Empty(t, h.Model.Issues(), "dismiss-issue removes the latest issue")
	require.NotContains(t, h.View(), "connection reset")

	h.Model.AddIssue(app.IssueWarn, "second issue", "", true, nil)
	require.Len(t, h.Model.Issues(), 1)
	h.Model.DismissIssue(id)
	require.Len(t, h.Model.Issues(), 1, "dismissing an already dismissed id is a no-op")
	h.Model.DismissIssue(h.Model.Issues()[0].ID)
	require.Empty(t, h.Model.Issues())
}

func TestE2EUnsentTextSurvivesSendFailure(t *testing.T) {
	h := e2eNew(t, e2eOptions{})
	h.Model.SetComposer("unsent message")
	cmd := h.Key("enter")
	require.NotNil(t, cmd)
	h.Drain(cmd)
	require.Equal(t, "unsent message", h.Model.Composer(), "a failed send must keep the draft")
	require.Empty(t, h.Model.Queue())
	require.Contains(t, h.View(), "no session; configure a model first")
}

func TestE2ESearchNavigateAndEscClear(t *testing.T) {
	h := e2eNew(t, e2eOptions{})
	h.Size(100, 24)
	first := &transcript.Prose{Text: "alpha in the first block"}
	second := &transcript.Prose{Text: "alpha in the second block"}
	third := &transcript.User{Text: "alpha in the third block"}
	h.Model.AppendBlock(first)
	h.Model.AppendBlock(second)
	h.Model.AppendBlock(third)
	h.Model.View()

	h.Key("ctrl+f")
	h.RequireModal("search")
	h.Type("alpha")
	require.Contains(t, h.View(), "1/3")

	h.Key("enter")
	require.Equal(t, 0, h.Model.ModalDepth())
	require.NotNil(t, h.Model.Snapshot().Context.Highlight, "enter keeps the highlight")
	selected := h.Model.Viewport().Selected()
	require.NotNil(t, selected)

	h.Key("n")
	next := h.Model.Viewport().Selected()
	require.NotNil(t, next)
	require.NotSame(t, selected, next, "n moves to the next match")
	require.True(t, h.Model.Viewport().Visible(next))
	h.Key("N")
	require.Same(t, selected, h.Model.Viewport().Selected(), "N returns to the previous match")

	// n only navigates with an empty composer; otherwise it types.
	h.Type("x")
	require.Equal(t, "x", h.Model.Composer())
	h.Key("n")
	require.Equal(t, "xn", h.Model.Composer(), "n types when the composer is not empty")
	require.Same(t, selected, h.Model.Viewport().Selected())

	h.Key("ctrl+u")
	require.Empty(t, h.Model.Composer())
	h.Key("esc")
	require.Nil(t, h.Model.Snapshot().Context.Highlight, "esc clears the search highlight")
}

func TestE2EHistoryInsertDoesNotSend(t *testing.T) {
	h := e2eNew(t, e2eOptions{})
	h.Size(100, 24)
	h.Model.Remember("first prompt")
	h.Model.Remember("second prompt")
	h.Model.SetComposer("draft")

	h.Key("ctrl+r")
	h.RequireModal("history")
	h.Type("sec")
	require.Contains(t, h.View(), "second prompt")
	h.Key("enter")
	require.Equal(t, 0, h.Model.ModalDepth())
	require.Equal(t, "second prompt", h.Model.Composer())
	require.Empty(t, h.Model.Queue(), "history insert must not send")
	require.NotContains(t, h.View(), "no session; configure a model first")

	// esc restores the draft and focus.
	h.Model.SetComposer("draft")
	h.Key("ctrl+r")
	h.Type("first")
	h.Key("esc")
	require.Equal(t, "draft", h.Model.Composer())
	require.Equal(t, 0, h.Model.ModalDepth())
}

func TestE2EOutputViewerScrollsAndReturnsFocus(t *testing.T) {
	h := e2eNew(t, e2eOptions{})
	h.Size(100, 24)
	lines := make([]string, 0, 60)
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("viewer line %02d", i))
	}
	h.Model.AppendBlock(&transcript.Tool{
		Name: "bash", Label: "big output", Output: strings.Join(lines, "\n"),
	})
	h.Model.View()

	h.Key("ctrl+x")
	h.RequireModal("bash big output")
	require.Contains(t, h.View(), "viewer line 01")
	require.NotContains(t, h.View(), "viewer line 60")

	h.Key("G")
	require.Contains(t, h.View(), "viewer line 60", "G scrolls the viewer to the end")
	h.Key("g")
	require.Contains(t, h.View(), "viewer line 01", "g returns to the start")
	h.Key("esc")
	require.Equal(t, 0, h.Model.ModalDepth())
	h.Type("x")
	require.Equal(t, "x", h.Model.Composer(), "focus returns to the composer")
}

func TestE2EToggleThinkingToolsAndClick(t *testing.T) {
	display := prefs.Defaults()
	h := e2eNew(t, e2eOptions{Display: &display, Catalog: e2eCatalog(), Model: "p/m"})
	h.Size(80, 20)
	h.Model.AppendBlock(&transcript.Thinking{Text: "hidden reasoning body", Took: time.Second})
	output := make([]string, 0, 12)
	for i := 1; i <= 12; i++ {
		output = append(output, fmt.Sprintf("output row %02d", i))
	}
	tool := &transcript.Tool{Name: "bash", Label: "toggles", Output: strings.Join(output, "\n")}
	h.Model.AppendBlock(tool)
	h.Model.View()

	require.NotContains(t, h.View(), "hidden reasoning body")
	require.Contains(t, h.View(), "more lines")

	h.Key("ctrl+t")
	require.True(t, h.Model.Display().Thinking)
	require.Contains(t, h.View(), "hidden reasoning body")

	h.Key("ctrl+o")
	require.True(t, h.Model.Display().Tools)
	require.Contains(t, h.View(), "output row 12")
	require.NotContains(t, h.View(), "more lines")

	h.Key("ctrl+o")
	require.False(t, h.Model.Display().Tools)
	require.Contains(t, h.View(), "more lines")

	// Clicking the tool row expands it per block without changing the global.
	h.ClickBlock(tool)
	require.NotNil(t, tool.Open)
	require.True(t, *tool.Open)
	require.Contains(t, h.View(), "output row 12", "clicking a tool row expands it")
	require.False(t, h.Model.Display().Tools)
}

func TestE2EModeCycle(t *testing.T) {
	h := e2eNew(t, e2eCatalogOpts())
	require.Equal(t, app.ModeSmart, h.Model.Mode())
	require.Contains(t, h.View(), "smart")
	h.Key("ctrl+m")
	require.Equal(t, app.ModePlan, h.Model.Mode())
	require.Contains(t, h.View(), "plan")
	h.Key("ctrl+m")
	require.Equal(t, app.ModeAuto, h.Model.Mode())
	h.Key("ctrl+m")
	require.Equal(t, app.ModeNormal, h.Model.Mode())
	h.Key("ctrl+m")
	require.Equal(t, app.ModeSmart, h.Model.Mode())
}

func e2eCatalogOpts() e2eOptions {
	return e2eOptions{Catalog: e2eCatalog(), Model: "p/m"}
}

func TestE2EAgentsOverviewOpenReturnWithoutInterrupt(t *testing.T) {
	h := e2eNew(t, e2eCatalogOpts())
	h.Size(100, 24)
	h.SeedAgents()
	h.Model.SetComposer("draft")

	h.Key("ctrl+g")
	h.RequireModal("Agents")
	require.Contains(t, h.View(), "helper")

	h.Key("r")
	require.Equal(t, 0, h.Model.ModalDepth(), "r returns to the lead transcript")
	require.Empty(t, h.Model.ViewedAgent())
	require.Equal(t, "draft", h.Model.Composer())
	require.Empty(t, h.Model.Queue())
	require.NotContains(t, h.View(), "interrupted", "returning must not interrupt a child")

	// Returning through esc also works and keeps the composer draft.
	h.Key("ctrl+g")
	h.RequireModal("Agents")
	h.Key("esc")
	require.Equal(t, 0, h.Model.ModalDepth())
}

func TestE2ETimelineOpensFiltersAndCloses(t *testing.T) {
	h := e2eNew(t, e2eCatalogOpts())
	h.Size(100, 30)
	h.SeedTimeline()
	h.Key("ctrl+y")
	h.RequireModal("Timeline")
	require.Contains(t, h.View(), "helper")
	require.Contains(t, h.View(), "permission")
	before := h.View()
	h.Key("tab")
	require.NotEqual(t, before, h.View(), "tab changes the timeline filter")
	h.Key("esc")
	require.Equal(t, 0, h.Model.ModalDepth())
}

func TestE2ESettingsSessionsAndRewindKeys(t *testing.T) {
	t.Run("settings", func(t *testing.T) {
		h := e2eNew(t, e2eCatalogOpts())
		h.Size(100, 24)
		h.Model.SetComposer("draft")
		h.Key("ctrl+,")
		h.RequireModal("Settings")
		require.Contains(t, h.View(), "Theme")
		h.Key("esc")
		require.Equal(t, 0, h.Model.ModalDepth())
		require.Equal(t, "draft", h.Model.Composer())
	})

	t.Run("sessions", func(t *testing.T) {
		h := e2eNew(t, e2eOptions{Store: e2eSeedSessions(t), Catalog: e2eCatalog(), Model: "p/m"})
		h.Size(100, 24)
		key := h.Model.KeyHint(keymap.Sessions)
		require.NotEmpty(t, key)
		h.Drain(h.Key(key))
		h.RequireModal("Sessions")
		require.Contains(t, h.View(), "Alpha")
		h.Key("esc")
		require.Equal(t, 0, h.Model.ModalDepth())
	})

	t.Run("rewind without a session", func(t *testing.T) {
		h := e2eNew(t, e2eOptions{})
		h.Size(100, 24)
		key := h.Model.KeyHint(keymap.Rewind)
		require.NotEmpty(t, key)
		cmd := h.Key(key)
		require.NotNil(t, cmd)
		h.Drain(cmd)
		require.Equal(t, 0, h.Model.ModalDepth())
		require.Contains(t, h.View(), "no session to rewind")
	})
}

func TestE2ERemappedKeybindingChangesBehaviorAndHelp(t *testing.T) {
	display := prefs.Defaults()
	display.Keybindings = map[string][]string{"search": {"ctrl+shift+f"}}
	h := e2eNew(t, e2eOptions{Display: &display, Catalog: e2eCatalog(), Model: "p/m"})
	h.Size(120, 40)
	require.Equal(t, "ctrl+shift+f", h.Model.KeyHint(keymap.Search))

	h.Model.AppendBlock(&transcript.Prose{Text: "alpha beta"})
	h.Key("ctrl+f")
	require.Equal(t, 0, h.Model.ModalDepth(), "the old key must not open search")

	h.Key("ctrl+shift+f")
	h.RequireModal("search")
	h.Type("alpha")
	require.Contains(t, h.View(), "1/1")
	h.Key("esc")
	require.Equal(t, 0, h.Model.ModalDepth())

	h.Key("?")
	h.RequireModal("help")
	require.Contains(t, h.View(), "ctrl+shift+f")
	require.Contains(t, h.View(), "(remapped)")
}

func TestE2ESelectionRevealAcrossResize(t *testing.T) {
	h := e2eNew(t, e2eOptions{})
	h.Size(60, 12)
	blocks := make([]*transcript.Prose, 0, 30)
	for i := range 30 {
		block := &transcript.Prose{Text: fmt.Sprintf("selection target %02d", i)}
		blocks = append(blocks, block)
		h.Model.AppendBlock(block)
	}
	h.Model.View()

	h.Model.Viewport().Home()
	h.Model.View()
	h.Model.Viewport().Select(blocks[0])
	require.Same(t, blocks[0], h.Model.Viewport().Selected())
	require.True(t, h.Model.Viewport().Visible(blocks[0]))

	h.Model.Viewport().MoveSelection(len(blocks) - 1)
	require.Same(t, blocks[len(blocks)-1], h.Model.Viewport().Selected())
	h.Model.View()
	require.True(t, h.Model.Viewport().Visible(blocks[len(blocks)-1]), "MoveSelection reveals the target")

	h.Size(40, 8)
	h.Model.View()
	h.Model.Viewport().RevealSelection()
	h.Model.View()
	require.True(t, h.Model.Viewport().Visible(blocks[len(blocks)-1]), "RevealSelection recovers the selection after resize")
}

// TestE2ELegacyKeysAsRemaps proves the originally requested keys still drive
// sessions and rewind when Deps.Prefs binds them, even though the built-in
// defaults moved to alt+s and alt+w to avoid terminal flow control.
func TestE2ELegacyKeysAsRemaps(t *testing.T) {
	display := prefs.Defaults()
	display.Keybindings = map[string][]string{
		"sessions": {"ctrl+s"},
		"rewind":   {"ctrl+shift+r"},
	}
	store := e2eSeedSessions(t)
	h := e2eNew(t, e2eOptions{
		Display: &display, Store: store, Catalog: e2eCatalog(), Model: "p/m",
	})
	h.Size(100, 24)
	require.Equal(t, "ctrl+s", h.Model.KeyHint(keymap.Sessions))
	require.Equal(t, "ctrl+shift+r", h.Model.KeyHint(keymap.Rewind))

	h.Drain(h.Key("ctrl+s"))
	h.RequireModal("Sessions")
	h.Key("esc")
	require.Equal(t, 0, h.Model.ModalDepth())

	noSession := e2eNew(t, e2eOptions{Display: &display})
	noSession.Size(100, 24)
	require.Equal(t, "ctrl+shift+r", noSession.Model.KeyHint(keymap.Rewind))
	cmd := noSession.Key("ctrl+shift+r")
	require.NotNil(t, cmd)
	noSession.Drain(cmd)
	require.Contains(t, noSession.View(), "no session to rewind")
}
