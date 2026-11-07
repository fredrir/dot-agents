package agentsview_test

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func fuzzAgentsNow() time.Time {
	return time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)
}

func fuzzAgentsEnv(width, height int) overlay.Env {
	return overlay.Env{
		Width: width, Height: height,
		Theme: theme.NewForProfile(true, colorprofile.TrueColor),
		Now:   fuzzAgentsNow(),
	}
}

func fuzzAgentsSeed() []struct {
	text, other          string
	width, height, index uint8
	empty                bool
} {
	return []struct {
		text, other          string
		width, height, index uint8
		empty                bool
	}{
		{"root\x00agent-a\x00running\x00fixing the bug\x00bash\x00s-1\x00idx\x00", "agent-b", 80, 24, 2, false},
		{"a\x00b\x00c\x00d", "e", 40, 16, 1, false},
		{"café 世界 🚀", "👩\u200d💻", 44, 20, 0, false},
		{"\x1b[31mred\x1b[0m\x00\u202eRTL\u200b\x00line\nbreak\x00status", "tool\there", 24, 12, 3, false},
		{"", "", 0, 0, 0, false},
		{"", "", 1, 1, 0, true},
		{"", "", 200, 60, 9, false},
		{"", "", 200, 60, 0, true},
	}
}

func FuzzOverviewRender(f *testing.F) {
	for _, seed := range fuzzAgentsSeed() {
		f.Add(seed.text, seed.other, seed.width, seed.height, seed.index, seed.empty)
	}
	f.Fuzz(func(t *testing.T, text, other string, widthArg, heightArg, indexArg uint8, empty bool) {
		width := int(widthArg) % 201
		height := int(heightArg) % 61
		now := fuzzAgentsNow()
		parts := strings.Split(text, "\x00")
		pick := func(i int) string { return parts[i%len(parts)] }

		var views []client.AgentView
		var names []string
		if !empty {
			count := 1 + (len(parts)+int(widthArg))%7
			for i := 0; i < count; i++ {
				names = append(names, fmt.Sprintf("%d-%s", i, pick(i)))
			}
			statuses := []string{"queued", "starting", "running", "done", "failed", "idle", pick(1)}
			for i, name := range names {
				parent := ""
				if i > 0 && i%2 == 0 {
					parent = names[0]
				}
				started := now.Add(-time.Duration(i+1) * time.Second)
				if i%3 == 0 {
					started = time.Time{}
				}
				views = append(views, client.AgentView{
					ID:            pick(i + 2),
					Name:          name,
					Parent:        parent,
					Status:        statuses[i%len(statuses)],
					Description:   pick(i + 3),
					CurrentTool:   pick(i + 4),
					Turns:         int64(indexArg) + int64(i),
					ToolCalls:     int64(heightArg) - int64(i),
					ContextTokens: int64(widthArg) * int64(i),
					Depth:         int32(i % 3),
					Session:       pick(i + 5),
					LastError:     pick(i + 6),
					StartedAt:     started,
				})
			}
		}
		unread := make(map[string]int, len(names)+1)
		for i, name := range names {
			unread[name] = (int(indexArg) + i) % 4
		}
		unread[pick(0)] = int(widthArg) % 5
		current := ""
		if len(names) > 0 && indexArg%3 != 0 {
			current = names[int(indexArg)%len(names)]
		}

		o := agentsview.NewOverview()
		o.Set(views, unread, current)
		env := fuzzAgentsEnv(width, height)
		lines := o.Render(env)
		if width <= 0 || height <= 0 {
			if lines != nil {
				t.Fatalf("Overview.Render at %dx%d returned %d lines", width, height, len(lines))
			}
			return
		}
		fuzzAgentsCheck(t, "Overview", lines, width, height)
		if again := o.Render(env); !fuzzAgentsEqual(again, lines) {
			t.Fatalf("Overview.Render is not deterministic at %dx%d", width, height)
		}

		// A second Set with the same snapshot must not change the output.
		o.Set(views, unread, current)
		if again := o.Render(env); !fuzzAgentsEqual(again, lines) {
			t.Fatalf("Overview.Render changed after an identical Set")
		}
	})
}

func FuzzTimelineRender(f *testing.F) {
	for _, seed := range fuzzAgentsSeed() {
		f.Add(seed.text, seed.other, seed.width, seed.height, seed.index, seed.empty)
	}
	f.Fuzz(func(t *testing.T, text, other string, widthArg, heightArg, indexArg uint8, empty bool) {
		width := int(widthArg) % 201
		height := int(heightArg) % 61
		now := fuzzAgentsNow()
		parts := strings.Split(text, "\x00")
		pick := func(i int) string { return parts[i%len(parts)] }

		kinds := []string{
			agentsview.KindDelegation,
			agentsview.KindMessage,
			agentsview.KindTool,
			agentsview.KindResult,
			agentsview.KindError,
			"unknown",
			pick(2),
		}
		var entries []agentsview.Entry
		var agents []string
		if !empty {
			count := 1 + (len(parts)+int(heightArg))%7
			for i := 0; i < count; i++ {
				agent := pick(i)
				agents = append(agents, agent)
				entries = append(entries, agentsview.Entry{
					At:     now.Add(time.Duration(i) * time.Second),
					Kind:   kinds[i%len(kinds)],
					Agent:  agent,
					Text:   pick(i + 1),
					Status: pick(i + 2),
					Unread: (int(indexArg)+i)%2 == 0,
				})
			}
		}
		tl := agentsview.NewTimeline()
		tl.SetEntries(entries)
		tl.SetAgents(append(agents, other))
		filter := pick(int(indexArg))
		switch indexArg % 4 {
		case 0:
			filter = ""
		case 1:
			filter = "all"
		}
		tl.SetFilter(filter)

		env := fuzzAgentsEnv(width, height)
		lines := tl.Render(env)
		if width <= 0 || height <= 0 {
			if lines != nil {
				t.Fatalf("Timeline.Render at %dx%d returned %d lines", width, height, len(lines))
			}
			return
		}
		fuzzAgentsCheck(t, "Timeline", lines, width, height)
		if again := tl.Render(env); !fuzzAgentsEqual(again, lines) {
			t.Fatalf("Timeline.Render is not deterministic at %dx%d", width, height)
		}
	})
}

func fuzzAgentsCheck(t *testing.T, name string, lines []string, width, height int) {
	t.Helper()
	if len(lines) > height {
		t.Fatalf("%s.Render returned %d lines, want at most %d", name, len(lines), height)
	}
	for i, line := range lines {
		if !utf8.ValidString(line) {
			t.Fatalf("%s line %d is not valid UTF-8: %q", name, i, line)
		}
		if got := xansi.StringWidth(line); got < 0 || got > width {
			t.Fatalf("%s line %d width %d outside 0..%d: %q", name, i, got, width, line)
		}
		plain := xansi.Strip(line)
		for _, r := range plain {
			if r == '\n' || r == '\r' || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
				t.Fatalf("%s line %d has control U+%04X: %q", name, i, r, plain)
			}
		}
	}
}

func fuzzAgentsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
