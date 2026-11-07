package agentsview_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
)

func requireNoAgentsEscapes(t *testing.T, lines []string) {
	t.Helper()
	for _, line := range lines {
		require.True(t, utf8.ValidString(line), "invalid UTF-8 %q", line)
		for _, r := range line {
			if r == 0x1b {
				continue // validated as SGR below
			}
			if (r >= 0x80 && r <= 0x9f) || (r < 0x20) || r == 0x7f {
				t.Fatalf("control rune %U in %q", r, line)
			}
		}
		for i := 0; i < len(line); {
			if line[i] != 0x1b {
				i++
				continue
			}
			j := i + 1
			allowed := false
			if j < len(line) && line[j] == '[' {
				k := j + 1
				for k < len(line) && line[k] >= 0x20 && line[k] <= 0x3f {
					k++
				}
				if k < len(line) && line[k] == 'm' {
					allowed = true
					i = k + 1
				}
			}
			require.True(t, allowed, "non-SGR escape in %q", line)
		}
	}
}

func TestOverviewSanitizesAgentFields(t *testing.T) {
	view := client.AgentView{
		ID: "evil", Name: "he\x1bPq#0;2;0;0;0\x1b\\lper\u202e", Parent: "le\x1b]0;pwn\x07ad", Depth: 1,
		Status: "run\x1b[2Jning", Description: "de\x1b]8;;https://evil\x1b\\sc\u202eript",
		LastError: "err\x1bPq#0\x1b\\or occ\x1b]52;c;Zm9v\x07urred", CurrentTool: "ba\x1b]0;pwn\x07sh",
		StartedAt: testNow.Add(-time.Minute),
	}
	overview := agentsview.NewOverview()
	overview.Set([]client.AgentView{view}, nil, "")
	lines := overview.Render(env(120, 20, testNow))
	requireNoAgentsEscapes(t, lines)
	plain := renderText(lines)
	require.Contains(t, plain, "helper")
	require.Contains(t, plain, "script")
	require.Contains(t, plain, "error occurred")
	require.Contains(t, plain, "bash")
	require.NotContains(t, plain, "\u202e")
}

func TestTimelineSanitizesEntriesAndFilter(t *testing.T) {
	name := "\x1b]0;pwn\x07build\u202e"
	timeline := agentsview.NewTimeline()
	timeline.SetAgents([]string{name})
	timeline.SetEntries([]agentsview.Entry{{
		At: testNow, Kind: agentsview.KindResult, Agent: name,
		Text:   "finished \x1bPq#0;2;0;0;0\x1b\\parser \x1b]8;;u\x1b\\ok\x1b]8;;\x1b\\",
		Status: "fail\x1b[2Jed", Unread: true,
	}})
	timeline.SetFilter(name)

	lines := timeline.Render(env(100, 20, testNow))
	requireNoAgentsEscapes(t, lines)
	plain := renderText(lines)
	require.Contains(t, plain, "build")
	require.Contains(t, plain, "finished parser ok")
	require.Contains(t, plain, "failed")
	require.Contains(t, plain, "agent: build")
	require.NotContains(t, plain, "\u202e")

	footer := timeline.Footer(env(100, 20, testNow))
	requireNoAgentsEscapes(t, []string{footer})
}

func TestPreviewSanitizesTerminalText(t *testing.T) {
	preview := agentsview.Preview("\x1b]8;;https://evil\x1b\\abc\u202edef\x1b]8;;\x1b\\\nnext", 20)
	require.Equal(t, "abcdef next", preview)
	require.NotContains(t, preview, "\x1b")
	require.NotContains(t, preview, "\u202e")
	require.LessOrEqual(t, len(preview), 20)
}

func TestTimelineUnknownKindIsSanitized(t *testing.T) {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries([]agentsview.Entry{{
		At: testNow, Kind: "bad\x05kind\x1b[2J", Agent: "build", Text: "entry", Status: "ok",
	}})
	lines := timeline.Render(env(120, 20, testNow))
	requireNoAgentsEscapes(t, lines)
	plain := renderText(lines)
	require.Contains(t, plain, "badkind")
	require.NotContains(t, plain, "\x05")
}

func TestTimelineEntryLineCountsStayStableAfterSanitizing(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	entries := make([]agentsview.Entry, 0, 8)
	for i := 0; i < 8; i++ {
		entries = append(entries, agentsview.Entry{
			At: base.Add(time.Duration(i) * time.Second), Kind: agentsview.KindTool,
			Agent: "build", Text: strings.Repeat("\x1b[2Jx", 40), Status: "ok",
		})
	}
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	lines := timeline.Render(env(60, 40, base.Add(time.Minute)))
	requireNoAgentsEscapes(t, lines)
	require.NotEmpty(t, lines)
}
