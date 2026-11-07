package welcome_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/welcome"
)

func fuzzWelcomeSeed() []struct {
	text       string
	other      string
	width      uint8
	height     uint8
	configured bool
} {
	return []struct {
		text       string
		other      string
		width      uint8
		height     uint8
		configured bool
	}{
		{"model\x00provider\x00project\x00problem\x00session\x00agent\x00v1\x00smart\x00hint\x00keys\x00warning", "ctrl+,", 80, 24, true},
		{"model\x00provider\x00cwd\x00problem", "enter", 40, 12, false},
		{"", "", 0, 0, false},
		{"", "", 1, 1, true},
		{"", "", 200, 60, false},
		{"café 世界 🚀", "👩\u200d💻", 84, 30, true},
		{"\x1b[31mred\x1b[0m\x00\u202eRTL\u200b", "a\nb\tc", 60, 20, true},
		{"model with a very long name that should wrap or truncate cleanly across several lines", "a very long control label that also needs room", 30, 8, true},
	}
}

func FuzzRender(f *testing.F) {
	for _, seed := range fuzzWelcomeSeed() {
		f.Add(seed.text, seed.other, seed.width, seed.height, seed.configured)
	}
	f.Fuzz(func(t *testing.T, text, other string, widthArg, heightArg uint8, configured bool) {
		width := int(widthArg) % 201
		height := int(heightArg) % 61
		parts := strings.Split(text, "\x00")
		pick := func(i int) string { return parts[i%len(parts)] }
		st := welcome.Status{
			Model:      pick(0),
			Thinking:   pick(1),
			Provider:   pick(2),
			Cwd:        pick(3),
			ConfigPath: pick(4),
			Problem:    pick(5),
			Session:    pick(6),
			Agent:      pick(7),
			Version:    pick(8),
			Configured: configured,
			Providers:  int(widthArg) % 4,
			Models:     int(heightArg) % 8,
			Working:    configured && widthArg&1 != 0,
			Mode:       pick(10),
			ModeHint:   pick(11),
			ModeKeys:   pick(12),
		}
		controls := []welcome.Control{
			{Keys: pick(13), Label: pick(14)},
			{Keys: other, Label: pick(0)},
		}
		th := theme.NewForProfile(true, colorprofile.TrueColor)

		lines := welcome.Render(th, st, width, height, controls)
		if width <= 0 || height <= 0 {
			if lines != nil {
				t.Fatalf("Render at %dx%d returned %d lines", width, height, len(lines))
			}
			return
		}
		// Raw values are only a crash/height smoke test. Invalid UTF-8 and
		// embedded control characters are not what the app supplies; the
		// sanitized variant below carries the width and safety contract.
		fuzzWelcomeCheckHeight(t, lines, height)

		// The same status with the raw control characters stripped is the
		// shape the app normally supplies. It must also be valid UTF-8 with
		// no control bytes once the theme's SGR sequences are removed.
		safe := st
		safe.Model = textsafe.OneLine(safe.Model)
		safe.Thinking = textsafe.OneLine(safe.Thinking)
		safe.Provider = textsafe.OneLine(safe.Provider)
		safe.Cwd = textsafe.OneLine(safe.Cwd)
		safe.ConfigPath = textsafe.OneLine(safe.ConfigPath)
		safe.Problem = textsafe.OneLine(safe.Problem)
		safe.Session = textsafe.OneLine(safe.Session)
		safe.Agent = textsafe.OneLine(safe.Agent)
		safe.Version = textsafe.OneLine(safe.Version)
		safe.Mode = textsafe.OneLine(safe.Mode)
		safe.ModeHint = textsafe.OneLine(safe.ModeHint)
		safe.ModeKeys = textsafe.OneLine(safe.ModeKeys)
		safeControls := []welcome.Control{
			{Keys: textsafe.OneLine(controls[0].Keys), Label: textsafe.OneLine(controls[0].Label)},
			{Keys: textsafe.OneLine(controls[1].Keys), Label: textsafe.OneLine(controls[1].Label)},
		}
		safeLines := welcome.Render(th, safe, width, height, safeControls)
		fuzzWelcomeCheckGeometry(t, safeLines, width, height)
		for i, line := range safeLines {
			plain := xansi.Strip(line)
			fuzzWelcomeCheckPlain(t, i, plain)
		}
	})
}

func fuzzWelcomeCheckHeight(t *testing.T, lines []string, height int) {
	t.Helper()
	if len(lines) != height {
		t.Fatalf("Render returned %d lines, want exactly %d", len(lines), height)
	}
}

func fuzzWelcomeCheckGeometry(t *testing.T, lines []string, width, height int) {
	t.Helper()
	fuzzWelcomeCheckHeight(t, lines, height)
	nonblank := 0
	for i, line := range lines {
		if got := xansi.StringWidth(line); got < 0 || got > width {
			t.Fatalf("line %d width %d outside 0..%d: %q", i, got, width, line)
		}
		if xansi.StringWidth(strings.TrimSpace(xansi.Strip(line))) > 0 {
			nonblank++
		}
	}
	if nonblank > 3 {
		t.Fatalf("welcome rendered %d non-blank lines at %dx%d", nonblank, width, height)
	}
}

func fuzzWelcomeCheckPlain(t *testing.T, index int, plain string) {
	t.Helper()
	for _, r := range plain {
		if r == '\n' || r == '\r' || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			t.Fatalf("line %d has control U+%04X after sanitized render: %q", index, r, plain)
		}
	}
}
