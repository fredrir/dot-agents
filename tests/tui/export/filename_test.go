package export_test

import (
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/export"
)

const (
	filenameStamp        = "-20240102-030405"
	filenameMaxBytes     = 200
	filenameMaxSlugBytes = 96
	filenameMaxSlugRunes = 48
)

var filenameAt = time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

func exportExtension(format export.Format) string {
	switch format {
	case export.Markdown:
		return ".md"
	case export.HTML:
		return ".html"
	default:
		return ".txt"
	}
}

// exportName returns the full base name, its slug part and the expected
// extension, failing when the timestamp or extension is not preserved.
func exportName(t *testing.T, title string, format export.Format) (name, slug, ext string) {
	t.Helper()
	name = export.Filename(title, format, filenameAt)
	ext = exportExtension(format)
	suffix := filenameStamp + ext
	require.True(t, strings.HasSuffix(name, suffix), "Filename(%q, %v) = %q, want suffix %q", title, format, name, suffix)
	return name, strings.TrimSuffix(name, suffix), ext
}

func requireSafeFilename(t *testing.T, name, slug, ext string) {
	t.Helper()
	require.NotEmpty(t, slug)
	require.LessOrEqual(t, len(name), filenameMaxBytes, "filename %q is %d bytes", name, len(name))
	require.LessOrEqual(t, len(slug), filenameMaxSlugBytes, "slug %q is %d bytes", slug, len(slug))
	require.LessOrEqual(t, utf8.RuneCountInString(slug), filenameMaxSlugRunes, "slug %q is %d runes", slug, utf8.RuneCountInString(slug))
	require.True(t, utf8.ValidString(name), "filename %q is not valid UTF-8", name)
	require.False(t, strings.HasPrefix(slug, "-"), "slug %q starts with a separator", slug)
	require.False(t, strings.HasSuffix(slug, "-"), "slug %q ends with a separator", slug)
	require.NotContains(t, slug, "--", "slug %q has a doubled separator", slug)
	require.NotContains(t, name, "/")
	require.NotContains(t, name, "\\")
	require.False(t, strings.HasPrefix(name, "."), "filename %q is a dot entry", name)
	require.LessOrEqual(t, strings.Count(name, "."), 1, "filename %q has more than one dot", name)
	require.True(t, strings.HasSuffix(name, ext))
	require.NotEqual(t, ".", strings.TrimSuffix(name, ext))
	require.False(t, isReservedStem(strings.TrimSuffix(name, ext)), "filename %q is a reserved device name", name)
	for _, r := range slug {
		require.True(t, r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r), "slug %q contains %q", slug, r)
	}
}

// isReservedStem mirrors the Windows rule: the name before the first dot may
// not be CON, PRN, AUX, NUL, CONIN$, CONOUT$ or COM0-9/LPT0-9.
func isReservedStem(s string) bool {
	upper := strings.ToUpper(s)
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(upper) == 4 &&
		(strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) &&
		upper[3] >= '0' && upper[3] <= '9'
}

func TestFilenameDeseretSpacesStayWithinByteBudget(t *testing.T) {
	// Minimized fuzz case: 48 four-byte Deseret letters joined by spaces gave a
	// 239-byte slug (258-byte name) because separators were not counted.
	letters := make([]string, 48)
	for i := range letters {
		letters[i] = "𐐀" // U+10400, four bytes
	}
	title := strings.Join(letters, " ")
	require.Greater(t, len(title), 239-48)

	name, slug, ext := exportName(t, title, export.Markdown)
	requireSafeFilename(t, name, slug, ext)
	require.LessOrEqual(t, len(name), filenameMaxBytes)
	require.LessOrEqual(t, len(slug), filenameMaxSlugBytes)
	// 19 letters plus 18 separators fill 94 bytes; the next 5-byte candidate
	// would cross the 96-byte slug cap and is dropped whole.
	require.Equal(t, 94, len(slug))
	require.Equal(t, 37, utf8.RuneCountInString(slug))
	require.Equal(t, 94+len(filenameStamp)+len(ext), len(name))
	lower := unicode.ToLower('𐐀')
	for _, r := range slug {
		require.True(t, r == '-' || r == lower, "unexpected rune %q in %q", r, slug)
	}
}

func TestFilenameSpaceOnlyTitleFallsBack(t *testing.T) {
	title := strings.Repeat(" ", 200)
	name, slug, ext := exportName(t, title, export.Text)
	requireSafeFilename(t, name, slug, ext)
	require.Equal(t, "transcript", slug)
	require.Equal(t, "transcript-20240102-030405.txt", name)
}

func TestFilenameManyCJKAndEmoji(t *testing.T) {
	titles := []string{
		strings.Repeat("日本語", 1000),
		strings.Repeat("🚀", 1000),
		strings.Repeat("日本語🚀", 1000),
		strings.Repeat("👩\u200d💻", 1000),
		strings.Repeat("café ", 500),
	}
	for _, title := range titles {
		name, slug, ext := exportName(t, title, export.HTML)
		requireSafeFilename(t, name, slug, ext)
		require.LessOrEqual(t, len(name), filenameMaxBytes, "title %q produced %d bytes", title, len(name))
		require.LessOrEqual(t, len(slug), filenameMaxSlugBytes)
		require.LessOrEqual(t, utf8.RuneCountInString(slug), filenameMaxSlugRunes)
		require.Equal(t, name, export.Filename(title, export.HTML, filenameAt))
	}
}

func TestFilenameExactLimits(t *testing.T) {
	// Rune cap: 200 ASCII letters reduce to exactly 48 runes.
	_, slug, _ := exportName(t, strings.Repeat("a", 200), export.Markdown)
	require.Equal(t, strings.Repeat("a", 48), slug)
	require.Equal(t, 48, len(slug))

	// Byte cap: 24 four-byte letters fill the 96-byte slug budget exactly; the
	// 25th letter would need 4 more bytes and is dropped at the rune boundary.
	lower := unicode.ToLower('𐐀')
	name, slug, ext := exportName(t, strings.Repeat("𐐀", 25), export.Markdown)
	require.Equal(t, strings.Repeat(string(lower), 24), slug)
	require.Equal(t, 96, len(slug))
	require.Equal(t, 24, utf8.RuneCountInString(slug))
	require.Equal(t, 96+len(filenameStamp)+len(ext), len(name))
	requireSafeFilename(t, name, slug, ext)

	// Longest supported suffix: 96-byte slug plus "-" + timestamp + ".html"
	// stays far below the 200-byte bound.
	longest := strings.Repeat("𐐀", 25)
	name, slug, ext = exportName(t, longest, export.HTML)
	require.Equal(t, 96+len(filenameStamp)+len(".html"), len(name))
	require.LessOrEqual(t, len(name), filenameMaxBytes)
	requireSafeFilename(t, name, slug, ext)
}

func TestFilenameNeverTrailsSeparator(t *testing.T) {
	titles := []string{
		"lead ",
		"lead ... ",
		"!!! ",
		strings.Repeat("a", 48) + " b",
		strings.Repeat("a ", 20),
		strings.Repeat("𐐀", 24) + " x",
		strings.Repeat("𐐀 ", 48),
		"日本語 🚀 日本語",
	}
	for _, title := range titles {
		name, slug, ext := exportName(t, title, export.Text)
		requireSafeFilename(t, name, slug, ext)
		require.False(t, strings.HasSuffix(slug, "-"), "slug %q from %q ends with a separator", slug, title)
	}
}

func TestFilenameDeterministic(t *testing.T) {
	title := "Review & merge <now> " + strings.Repeat("👩\u200d💻", 100)
	first, slug, ext := exportName(t, title, export.HTML)
	requireSafeFilename(t, first, slug, ext)
	require.Equal(t, "review-merge-now", slug)
	for i := 0; i < 5; i++ {
		require.Equal(t, first, export.Filename(title, export.HTML, filenameAt))
	}
}

func TestFilenameAvoidsReservedDeviceNames(t *testing.T) {
	reserved := []string{"CON", "con", "PrN", "AUX", "NUL", "COM1", "com9", "LPT1", "lpt9"}
	for _, title := range reserved {
		name, slug, ext := exportName(t, title, export.Text)
		requireSafeFilename(t, name, slug, ext)
		require.Equal(t, "transcript", slug, "title %q should fall back", title)
		require.Equal(t, "transcript-20240102-030405.txt", name)
	}
	// Device names inside longer titles are not reserved, and the $ of
	// CONIN$/CONOUT$ is simply dropped.
	for title, want := range map[string]string{
		"CONSOLE notes": "console-notes",
		"CONIN$":        "conin",
		"CONOUT$":       "conout",
	} {
		name, slug, ext := exportName(t, title, export.Text)
		requireSafeFilename(t, name, slug, ext)
		require.Equal(t, want, slug, "title %q", title)
	}
}

func TestFilenameExtensionPerFormat(t *testing.T) {
	title := strings.Repeat("𐐀 ", 500)
	for _, tc := range []struct {
		format export.Format
		ext    string
	}{
		{export.Markdown, ".md"},
		{export.HTML, ".html"},
		{export.Text, ".txt"},
		{export.Format(42), ".txt"},
	} {
		name, slug, ext := exportName(t, title, tc.format)
		require.Equal(t, tc.ext, ext)
		require.True(t, strings.HasSuffix(name, tc.ext), "name %q should end with %q", name, tc.ext)
		requireSafeFilename(t, name, slug, ext)
	}
}

func TestFilenameInvalidUTF8(t *testing.T) {
	name, slug, ext := exportName(t, "bad \xff\xfe utf8", export.Markdown)
	requireSafeFilename(t, name, slug, ext)
	require.Equal(t, "bad-utf8", slug)
	require.True(t, utf8.ValidString(name))
}
