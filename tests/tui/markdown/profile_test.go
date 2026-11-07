package markdown_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// profileDoc exercises every Markdown construct that used to leak truecolor:
// prose, inline code, a link, attributes and a fenced Go block.
const profileDoc = "# Heading\n\n" +
	"A paragraph with **bold text**, *italic text*, `inline code`, and a [link](https://example.test/path).\n\n" +
	"```go\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n"

func renderProfile(profile colorprofile.Profile, dark bool) string {
	return strings.Join(markdown.New(theme.NewForProfile(dark, profile)).Render(profileDoc, 72), "\n")
}

func streamProfile(profile colorprofile.Profile, dark bool) string {
	// Pad the document past streamFullRenderLimit so the fast streaming path
	// (inline styles, code lines) is exercised instead of glamour.
	doc := profileDoc + "\n" + strings.Repeat("Filler sentence for the streaming threshold and wrapping. ", 40)
	return strings.Join(markdown.New(theme.NewForProfile(dark, profile)).RenderStreaming(doc, 72), "\n")
}

// sgrColorSequences returns every SGR escape in s that sets a foreground or
// background color, including the 38/48 extended forms.
func sgrColorSequences(s string) []string {
	var found []string
	for i := 0; i < len(s); {
		start := strings.Index(s[i:], "\x1b[")
		if start < 0 {
			break
		}
		start += i
		end := start + 2
		for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == ';') {
			end++
		}
		if end >= len(s) || s[end] != 'm' {
			i = start + 2
			continue
		}
		if sgrSetsColor(s[start+2 : end]) {
			found = append(found, s[start:end+1])
		}
		i = end + 1
	}
	return found
}

// hasSGRParam reports whether any SGR sequence in s carries param.
func hasSGRParam(s string, param int) bool {
	for i := 0; i < len(s); {
		start := strings.Index(s[i:], "\x1b[")
		if start < 0 {
			return false
		}
		start += i
		end := start + 2
		for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == ';') {
			end++
		}
		if end >= len(s) || s[end] != 'm' {
			i = start + 2
			continue
		}
		for _, field := range strings.Split(s[start+2:end], ";") {
			if value, err := strconv.Atoi(field); err == nil && value == param {
				return true
			}
		}
		i = end + 1
	}
	return false
}

func sgrSetsColor(params string) bool {
	for _, field := range strings.Split(params, ";") {
		value, err := strconv.Atoi(field)
		if err != nil {
			continue
		}
		switch {
		case value == 38 || value == 48:
			return true
		case value >= 30 && value <= 37, value >= 40 && value <= 47,
			value >= 90 && value <= 97, value >= 100 && value <= 107:
			return true
		}
	}
	return false
}

func TestRenderDegradesToTheColorProfile(t *testing.T) {
	cases := []struct {
		name    string
		profile colorprofile.Profile
	}{
		{name: "truecolor", profile: colorprofile.TrueColor},
		{name: "ansi256", profile: colorprofile.ANSI256},
		{name: "ansi", profile: colorprofile.ANSI},
		{name: "nocolor", profile: colorprofile.ASCII},
	}
	for _, dark := range []bool{true, false} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		for _, tc := range cases {
			t.Run(themeName+"/"+tc.name, func(t *testing.T) {
				for _, rendered := range []struct {
					path string
					text string
				}{
					{path: "committed", text: renderProfile(tc.profile, dark)},
					{path: "streaming", text: streamProfile(tc.profile, dark)},
				} {
					text := rendered.text
					plain := strings.ReplaceAll(xansi.Strip(text), "\n", " ")
					require.Contains(t, plain, "inline code", rendered.path)
					require.Contains(t, plain, "Heading", rendered.path)

					// Attributes must survive every profile. Glamour folds them
					// into the same SGR as the color (for example
					// "\x1b[38;5;234;3m"), so look at the parameters, not the
					// literal "\x1b[3m" sequence.
					require.True(t, hasSGRParam(text, 1), "%s: bold lost", rendered.path)
					require.True(t, hasSGRParam(text, 3), "%s: italic lost", rendered.path)
					for _, code := range sgrColorSequences(text) {
						switch tc.profile {
						case colorprofile.TrueColor:
							// Truecolor may use any form.
						case colorprofile.ANSI256:
							require.NotContains(t, code, "38;2;", "%s: truecolor leaked", rendered.path)
							require.NotContains(t, code, "48;2;", "%s: truecolor leaked", rendered.path)
						case colorprofile.ANSI:
							require.NotContains(t, code, "38;2;", "%s: truecolor leaked", rendered.path)
							require.NotContains(t, code, "48;2;", "%s: truecolor leaked", rendered.path)
							require.NotContains(t, code, "38;5;", "%s: 256-color leaked", rendered.path)
							require.NotContains(t, code, "48;5;", "%s: 256-color leaked", rendered.path)
						case colorprofile.ASCII:
							t.Fatalf("%s: monochrome emitted a color: %q", rendered.path, code)
						default:
							t.Fatalf("%s: unexpected profile %v", rendered.path, tc.profile)
						}
					}
					if tc.profile == colorprofile.TrueColor {
						require.Contains(t, text, "38;2;", "%s: no truecolor at all", rendered.path)
					}
				}
			})
		}
	}
}

func TestRenderNoColorHasNoColorEscapes(t *testing.T) {
	for _, dark := range []bool{true, false} {
		lines := markdown.New(theme.NewForProfile(dark, colorprofile.ASCII)).Render(profileDoc, 72)
		joined := strings.Join(lines, "\n")
		require.Empty(t, sgrColorSequences(joined), "monochrome Markdown must not set colors")
		require.NotContains(t, joined, "\x1b[38", "monochrome must not use extended colors")
		require.NotContains(t, joined, "\x1b[48", "monochrome must not use extended backgrounds")
		// Plain text survives, markers are gone and the fence is not leaked.
		plain := xansi.Strip(joined)
		require.Contains(t, plain, "inline code")
		require.Contains(t, plain, "println")
		require.NotContains(t, plain, "```")
	}
}

func TestRenderProfilesStayWithinWidth(t *testing.T) {
	doc := profileDoc + strings.Repeat("A long paragraph that has to wrap across several rows. ", 10)
	for _, profile := range []colorprofile.Profile{
		colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI, colorprofile.ASCII,
	} {
		r := markdown.New(theme.NewForProfile(true, profile))
		for _, lines := range [][]string{r.Render(doc, 40), r.RenderStreaming(doc+strings.Repeat("pad ", 400), 40)} {
			for i, line := range lines {
				require.LessOrEqual(t, xansi.StringWidth(line), 40, "%s line %d: %q", profile, i, xansi.Strip(line))
			}
		}
	}
}

func TestRenderCachesPerProfile(t *testing.T) {
	// A renderer is built for one theme, so a profile change must build a new
	// renderer and never serve the previous profile's lines from its cache.
	truecolor := markdown.New(theme.NewForProfile(true, colorprofile.TrueColor))
	mono := markdown.New(theme.NewForProfile(true, colorprofile.ASCII))

	colored := truecolor.Render(profileDoc, 72)
	plain := mono.Render(profileDoc, 72)
	require.Contains(t, strings.Join(colored, "\n"), "38;2;")
	require.Empty(t, sgrColorSequences(strings.Join(plain, "\n")))
	require.False(t, reflect.DeepEqual(colored, plain), "profile change served stale cached lines")

	// Repeated renders still hit the per-profile cache.
	before := mono.CacheStats().Hits
	mono.Render(profileDoc, 72)
	require.Equal(t, before+1, mono.CacheStats().Hits)
}
