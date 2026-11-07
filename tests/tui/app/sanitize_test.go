package app_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

// requireNoAppEscapes scans a whole rendered screen. Only well-formed SGR may
// survive; every other ESC/CSI/OSC/DCS/APC, C0/C1 control and invalid UTF-8
// fails the test.
func requireNoAppEscapes(t *testing.T, content string) {
	t.Helper()
	require.True(t, utf8.ValidString(content), "view is valid UTF-8")
	for _, r := range content {
		if r == 0x1b || r == '\n' {
			continue // ESC validated as SGR below
		}
		if (r >= 0x80 && r <= 0x9f) || (r < 0x20) || r == 0x7f {
			t.Fatalf("control rune %U in %q", r, content)
		}
	}
	for i := 0; i < len(content); {
		if content[i] != 0x1b {
			i++
			continue
		}
		j := i + 1
		allowed := false
		if j < len(content) && content[j] == '[' {
			k := j + 1
			for k < len(content) && content[k] >= 0x20 && content[k] <= 0x3f {
				k++
			}
			if k < len(content) && content[k] == 'm' {
				allowed = true
				i = k + 1
			}
		}
		require.True(t, allowed, "non-SGR escape in view: %q", content[max(i-20, 0):min(i+40, len(content))])
	}
}

func TestPermissionPreviewSanitizesModelText(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 32)
	model.SetPermissionDecider(func(string, agent.Decision) {})

	request := agent.ApprovalRequest{
		CallID: "call-evil", Class: agent.ToolClassMutating,
		Tool:   "ba\x1bPq#0;2;0;0;0\x1b\\sh",
		Label:  "la\x1b]0;pwn\x07bel",
		Risk:   agent.Risk{Reason: "ri\x1b[2Jsk\u202e reason"},
		Reason: "rea\x1bPq#0\x1b\\son", Pattern: "pa\x1b]8;;https://evil\x1b\\ttern\x1b]8;;\x1b\\",
		Preview:   "\x1b]8;;https://evil\x1b\\click\x1b]8;;\x1b\\ me\n\x1bPq#0;2;0;0;0\x1b\\safe\u202e text",
		Arguments: json.RawMessage(`{"cmd":"\u001b[2Jarg"}`),
	}
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	require.Equal(t, 1, model.ModalDepth())

	raw := model.View().Content
	requireNoAppEscapes(t, raw)
	plain := xansi.Strip(raw)
	for _, want := range []string{"bash", "label", "risk reason", "click me", "safe text", "pattern"} {
		require.Contains(t, plain, want)
	}
	require.NotContains(t, plain, "\u202e")

	// Arguments are the fallback body and are just as untrusted.
	request2 := agent.ApprovalRequest{
		CallID: "call-args", Class: agent.ToolClassOther, Tool: "read", Label: "file",
		Arguments: json.RawMessage(`{"path":"a` + "\x1b]0;pwn\x07" + `rg"}`),
	}
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalResolved, Approval: &request, Decision: agent.Deny})
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request2})
	requireNoAppEscapes(t, model.View().Content)
	require.Contains(t, xansi.Strip(model.View().Content), "arg")
}

func TestRewindSanitizesPathsDetailsAndReasons(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	target := app.RewindTarget{
		Index: 0, Kind: "checkpoint",
		Tool:    "ed\x1b[2Jit",
		Path:    "di\x1b]8;;https://evil\x1b\\r/a\u202eb.go",
		Detail:  "det\x1bPq#0\x1b\\ail",
		Preview: "pre\x1b]0;pwn\x07view",
		Reason:  "rea\x1bPq#0;2;0;0;0\x1b\\son",
	}
	model.OpenRewind([]app.RewindTarget{target}, func(app.RewindTarget, app.RewindMode) tea.Cmd { return nil })

	raw := model.View().Content
	requireNoAppEscapes(t, raw)
	plain := xansi.Strip(raw)
	require.Contains(t, plain, "edit")
	require.Contains(t, plain, "dir/ab.go")
	require.Contains(t, plain, "reason")
	require.NotContains(t, plain, "\u202e")
}

func TestAgentNameAndToastLikeIssuesAreSanitized(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	view := b3AgentView("he\x1bPq#0;2;0;0;0\x1b\\lper\u202e", 1, "running")
	view.Description = "de\x1b]8;;https://evil\x1b\\sc\u202eript"
	view.CurrentTool = "ba\x1b]0;pwn\x07sh"
	model.FeatureTeam(b3TeamUpdate(view))

	_ = b3Press(model, 'g', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	raw := model.View().Content
	requireNoAppEscapes(t, raw)
	plain := xansi.Strip(raw)
	require.Contains(t, plain, "helper")
	require.Contains(t, plain, "script")
	require.NotContains(t, plain, "\u202e")
	model.PopModal()

	model.AddIssue(app.IssueWarn, "bad\x1b]0;pwn\x07 text", "detail\x1bPq#0\x1b\\ here", true, nil)
	raw = model.View().Content
	requireNoAppEscapes(t, raw)
	plain = xansi.Strip(raw)
	require.Contains(t, plain, "bad text")
	require.Contains(t, plain, "detail here")
}

func TestWelcomeSanitizesConfigError(t *testing.T) {
	model := b3NewModel(t, app.Deps{
		ConfigPath: "/tmp/\x1b]0;pwn\x07settings.json",
		ConfigErr:  errors.New("bad\x1bPq#0\x1b\\ config \u202ehere"),
	})
	b3Size(t, model, 110, 30)
	raw := model.View().Content
	requireNoAppEscapes(t, raw)
	plain := xansi.Strip(raw)
	// The error belongs to the issue banner; the welcome only names the
	// missing model and the key that opens setup.
	require.Contains(t, plain, "configuration could not be loaded")
	require.Contains(t, plain, "bad config here")
	require.Contains(t, plain, "ctrl+, set up a model")
	require.NotContains(t, plain, "settings.json", "the welcome no longer prints the config path")
	require.NotContains(t, plain, "pwn")
	require.NotContains(t, plain, "\u202e")
}

func TestSanitizedTextKeepsAlignment(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 80, 24)
	request := agent.ApprovalRequest{
		CallID: "call-align", Class: agent.ToolClassMutating,
		Tool: "bash", Label: strings.Repeat("\x1b[2Jx", 40),
		Preview: "\x1bPq#0;2;0;0;0\x1b\\" + strings.Repeat("y", 300),
		Risk:    agent.Risk{Reason: "why"},
	}
	model.SetPermissionDecider(func(string, agent.Decision) {})
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	lines := model.View().Content
	requireNoAppEscapes(t, lines)
	for i, line := range strings.Split(lines, "\n") {
		require.LessOrEqual(t, xansi.StringWidth(line), 80, "line %d exceeds the screen width", i)
	}
}
