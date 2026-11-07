package sessions_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/sessions"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func fuzzSessionsNow() time.Time {
	return time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)
}

func fuzzSessionsEnv(width, height int) overlay.Env {
	return overlay.Env{
		Width: width, Height: height,
		Theme: theme.NewForProfile(true, colorprofile.TrueColor),
		Now:   fuzzSessionsNow(),
	}
}

func fuzzSessionsSeed() []struct {
	text, other         string
	width, height, page uint8
	total, empty        bool
} {
	return []struct {
		text, other         string
		width, height, page uint8
		total, empty        bool
	}{
		{"session-a\x00Alpha\x00first preview\x00project-a\x00session-b\x00Beta\x00second preview\x00project-b", "session-c", 80, 24, 20, true, false},
		{"a\x00b\x00c\x00d", "e", 68, 20, 0, false, false},
		{"café 世界 🚀", "👩\u200d💻", 40, 10, 1, true, false},
		{"\x1b[31mred\x1b[0m\x00\u202eRTL\u200b\x00line\nbreak", "tab\there", 30, 5, 3, true, false},
		{"", "", 0, 0, 0, false, false},
		{"", "", 1, 1, 0, false, false},
		{"", "", 200, 60, 10, true, false},
		{"", "", 80, 24, 0, false, true},
	}
}

func FuzzRender(f *testing.F) {
	for _, seed := range fuzzSessionsSeed() {
		f.Add(seed.text, seed.other, seed.width, seed.height, seed.page, seed.total, seed.empty)
	}
	f.Fuzz(func(t *testing.T, text, other string, widthArg, heightArg, pageArg uint8, totalArg, empty bool) {
		width := int(widthArg) % 201
		height := int(heightArg) % 61
		now := fuzzSessionsNow()
		parts := strings.Split(text, "\x00")
		pick := func(i int) string { return parts[i%len(parts)] }

		var items []sessions.Item
		var projects []sessions.Project
		if !empty {
			count := 1 + (len(parts)+int(widthArg))%7
			for i := 0; i < count; i++ {
				items = append(items, sessions.Item{
					ID:        pick(i),
					Name:      pick(i + 1),
					Preview:   pick(i + 2),
					Project:   pick(i + 3),
					UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
					Messages:  int(pageArg) + i,
				})
			}
			for i := 0; i < 1+(len(parts)+int(heightArg))%4; i++ {
				projects = append(projects, sessions.Project{Cwd: pick(i), Conversations: i + int(pageArg)%5})
			}
		}
		total := 0
		if totalArg {
			total = len(items) + int(pageArg)%7
		}
		m := sessions.New(sessions.Options{
			Items:    items,
			Projects: projects,
			Current:  pick(0),
			PageSize: int(pageArg) % 25,
			Total:    total,
		})
		env := fuzzSessionsEnv(width, height)
		lines := m.Render(env)
		if width <= 0 {
			if lines != nil {
				t.Fatalf("Render at %dx%d returned %d lines", width, height, len(lines))
			}
			if footer := m.Footer(env); footer != "" {
				t.Fatalf("Footer at width %d = %q, want empty", width, footer)
			}
			return
		}
		if height <= 0 {
			if lines != nil {
				t.Fatalf("Render at %dx%d returned %d lines", width, height, len(lines))
			}
			// Footer depends only on width and may still be non-empty.
			return
		}
		if len(lines) > height {
			t.Fatalf("Render returned %d lines, want at most %d", len(lines), height)
		}
		for i, line := range lines {
			if !utf8.ValidString(line) {
				t.Fatalf("line %d is not valid UTF-8: %q", i, line)
			}
			if got := xansi.StringWidth(line); got < 0 || got > width {
				t.Fatalf("line %d width %d outside 0..%d: %q", i, got, width, line)
			}
		}
		footer := m.Footer(env)
		if got := xansi.StringWidth(footer); got > width {
			t.Fatalf("footer width %d exceeds %d: %q", got, width, footer)
		}
		if !utf8.ValidString(footer) {
			t.Fatalf("footer is not valid UTF-8: %q", footer)
		}

		// Render is a pure function of the model and environment.
		if again := m.Render(env); strings.Join(again, "\x00") != strings.Join(lines, "\x00") {
			t.Fatalf("Render is not deterministic at %dx%d", width, height)
		}

		// A loading state adds a short suffix but must keep the geometry.
		m.SetLoading(true)
		for i, line := range m.Render(env) {
			if got := xansi.StringWidth(line); got > width {
				t.Fatalf("loading line %d width %d exceeds %d: %q", i, got, width, line)
			}
		}
	})
}
