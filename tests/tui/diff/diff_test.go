package diff_test

import (
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const editOutput = `edited internal/tui/diff/diff.go (2 replacements)

--- internal/tui/diff/diff.go
+++ internal/tui/diff/diff.go
@@ -10,3 +10,4 @@ func Parse(text string) File {
 	one
-	old
+	new
+	extra
 	last
`

func sample() diff.File {
	return diff.Parse("edited foo.go\n\n" +
		"--- foo.go\n" +
		"+++ foo.go\n" +
		"@@ -1,3 +1,4 @@ func main() {\n" +
		" context\n" +
		"-old\n" +
		"+new\n" +
		"+extra\n" +
		" more\n")
}

func plain(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = xansi.Strip(line)
	}
	return out
}

func requireWidth(t *testing.T, lines []string, width int) {
	t.Helper()
	for i, line := range lines {
		require.LessOrEqual(t, xansi.StringWidth(line), width, "line %d exceeds width %d: %q", i, width, line)
	}
}

func TestParseEditOutput(t *testing.T) {
	f := diff.Parse(editOutput)

	require.Equal(t, "internal/tui/diff/diff.go", f.Path)
	require.Equal(t, 2, f.Added)
	require.Equal(t, 1, f.Removed)
	require.Equal(t, 1, f.Hunks)
	require.Len(t, f.Lines, 8)

	require.Equal(t, diff.Header, f.Lines[0].Kind)
	require.Equal(t, "--- internal/tui/diff/diff.go", f.Lines[0].Text)
	require.Equal(t, diff.Header, f.Lines[1].Kind)
	require.Equal(t, "+++ internal/tui/diff/diff.go", f.Lines[1].Text)

	hunk := f.Lines[2]
	require.Equal(t, diff.Hunk, hunk.Kind)
	require.Equal(t, "@@ -10,3 +10,4 @@ func Parse(text string) File {", hunk.Text)
	require.False(t, hunk.HasOld)
	require.False(t, hunk.HasNew)

	context := f.Lines[3]
	require.Equal(t, diff.Context, context.Kind)
	require.Equal(t, "\tone", context.Text)
	require.Equal(t, 10, context.OldNo)
	require.Equal(t, 10, context.NewNo)
	require.True(t, context.HasOld)
	require.True(t, context.HasNew)

	deleted := f.Lines[4]
	require.Equal(t, diff.Del, deleted.Kind)
	require.Equal(t, "\told", deleted.Text)
	require.Equal(t, 11, deleted.OldNo)
	require.True(t, deleted.HasOld)
	require.False(t, deleted.HasNew)
	require.Zero(t, deleted.NewNo)

	added := f.Lines[5]
	require.Equal(t, diff.Add, added.Kind)
	require.Equal(t, "\tnew", added.Text)
	require.Equal(t, 11, added.NewNo)
	require.True(t, added.HasNew)
	require.False(t, added.HasOld)

	require.Equal(t, 12, f.Lines[6].NewNo)
	require.Equal(t, 12, f.Lines[7].OldNo)
	require.Equal(t, 13, f.Lines[7].NewNo)
}

func TestParseRawUnifiedDiffStripsGitPrefixes(t *testing.T) {
	f := diff.Parse("--- a/main.go\t2026-01-02 03:04:05\n" +
		"+++ b/main.go\t2026-01-02 03:04:06\n" +
		"@@ -1,2 +1,2 @@\n" +
		" package main\n" +
		"-old\n" +
		"+new\n")

	require.Equal(t, "main.go", f.Path)
	require.Equal(t, 1, f.Added)
	require.Equal(t, 1, f.Removed)
	require.Equal(t, 1, f.Hunks)
	require.Len(t, f.Lines, 6)
	require.Equal(t, diff.Add, f.Lines[5].Kind)
	require.Equal(t, "new", f.Lines[5].Text)
}

func TestParseGitStyleHeaders(t *testing.T) {
	f := diff.Parse("diff --git a/internal/foo.go b/internal/foo.go\n" +
		"index 1234567..89abcde 100644\n" +
		"--- a/internal/foo.go\n" +
		"+++ b/internal/foo.go\n" +
		"@@ -3,2 +3,3 @@ func Foo() {\n" +
		" \tx := 1\n" +
		"+\ty := 2\n" +
		" \treturn\n")

	require.Equal(t, "internal/foo.go", f.Path)
	require.Equal(t, 1, f.Added)
	require.Zero(t, f.Removed)
	require.Equal(t, 1, f.Hunks)
	require.Len(t, f.Lines, 8)
	require.Equal(t, diff.Header, f.Lines[0].Kind)
	require.Equal(t, diff.Header, f.Lines[1].Kind)
	require.Equal(t, 4, f.Lines[6].NewNo)
	require.Equal(t, 5, f.Lines[7].NewNo)
}

func TestParseNewFileAndRename(t *testing.T) {
	created := diff.Parse("diff --git a/new.go b/new.go\n" +
		"new file mode 100644\n" +
		"index 0000000..1234567\n" +
		"--- /dev/null\n" +
		"+++ b/new.go\n" +
		"@@ -0,0 +1,2 @@\n" +
		"+package new\n" +
		"+func New() {}\n")
	require.Equal(t, "new.go", created.Path)
	require.Equal(t, 2, created.Added)
	require.Zero(t, created.Removed)
	require.Equal(t, 1, created.Hunks)
	require.Equal(t, 1, created.Lines[6].NewNo)
	require.Equal(t, 2, created.Lines[7].NewNo)

	renamed := diff.Parse("diff --git a/old.go b/new.go\n" +
		"similarity index 100%\n" +
		"rename from old.go\n" +
		"rename to new.go\n")
	require.Equal(t, "new.go", renamed.Path)
	require.Len(t, renamed.Lines, 4)
	require.Zero(t, renamed.Added)
	require.Zero(t, renamed.Removed)
}

func TestParseDeletedFile(t *testing.T) {
	f := diff.Parse("diff --git a/old.go b/old.go\n" +
		"deleted file mode 100644\n" +
		"index 1234567..0000000\n" +
		"--- a/old.go\n" +
		"+++ /dev/null\n" +
		"@@ -1,2 +0,0 @@\n" +
		"-a\n" +
		"-b\n")
	require.Equal(t, "old.go", f.Path)
	require.Equal(t, 2, f.Removed)
	require.Zero(t, f.Added)
	require.Equal(t, 1, f.Hunks)
	require.Equal(t, 1, f.Lines[6].OldNo)
	require.Equal(t, 2, f.Lines[7].OldNo)
	require.False(t, f.Lines[6].HasNew)
}

func TestParseSecondHunkResetsLineNumbers(t *testing.T) {
	f := diff.Parse("--- a/x\n" +
		"+++ b/x\n" +
		"@@ -1,1 +1,1 @@\n" +
		"-a\n" +
		"+b\n" +
		"@@ -10,1 +10,2 @@\n" +
		" c\n" +
		"+d\n")
	require.Equal(t, 2, f.Hunks)
	require.Equal(t, 2, f.Added)
	require.Equal(t, 1, f.Removed)
	require.Equal(t, 1, f.Lines[3].OldNo)
	require.Equal(t, diff.Hunk, f.Lines[5].Kind)
	require.Equal(t, 10, f.Lines[6].OldNo)
	require.Equal(t, 11, f.Lines[7].NewNo)
}

func TestParseQuotedGitPath(t *testing.T) {
	f := diff.Parse("diff --git \"a/foo bar.go\" \"b/foo bar.go\"\n" +
		"index 1234567..89abcde 100644\n" +
		"--- \"a/foo bar.go\"\n" +
		"+++ \"b/foo bar.go\"\n" +
		"@@ -1 +1 @@\n" +
		"-a\n" +
		"+b\n")
	require.Equal(t, "foo bar.go", f.Path)
	require.Equal(t, 1, f.Added)
	require.Equal(t, 1, f.Removed)
}

func TestParseFallbackAndBareHunk(t *testing.T) {
	f := diff.ParseWithPath("@@ -1 +1 @@\n-a\n+b\n", "pkg/file.go")
	require.Equal(t, "pkg/file.go", f.Path)
	require.Equal(t, 1, f.Added)
	require.Equal(t, 1, f.Removed)
	require.Equal(t, 1, f.Hunks)
	require.Equal(t, "pkg/other.go", diff.ParseWithPath("", "pkg/other.go").Path)
}

func TestParseCRLF(t *testing.T) {
	f := diff.Parse("edited a.go\r\n\r\n--- a.go\r\n+++ a.go\r\n@@ -1 +1 @@\r\n-x\r\n+y\r\n")
	require.Equal(t, "a.go", f.Path)
	require.Equal(t, 1, f.Added)
	require.Equal(t, 1, f.Removed)
	require.Equal(t, diff.Add, f.Lines[len(f.Lines)-1].Kind)
	require.Equal(t, "y", f.Lines[len(f.Lines)-1].Text)
}

func TestParseNoNewlineMarkerDoesNotAdvanceNumbers(t *testing.T) {
	f := diff.Parse("--- a.txt\n" +
		"+++ a.txt\n" +
		"@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"\\ No newline at end of file\n" +
		"+c\n")
	require.Equal(t, 1, f.Added)
	require.Equal(t, 1, f.Removed)
	require.Equal(t, 1, f.Hunks)

	var meta *diff.Line
	for i := range f.Lines {
		if f.Lines[i].Kind == diff.Meta {
			meta = &f.Lines[i]
		}
	}
	require.NotNil(t, meta)
	require.Equal(t, "\\ No newline at end of file", meta.Text)
	require.False(t, meta.HasOld)
	require.False(t, meta.HasNew)
	require.Equal(t, 2, f.Lines[6].NewNo)
}

func TestRenderFullDiff(t *testing.T) {
	th := theme.New(true)
	f := sample()
	out := diff.Render(th, f, 80, diff.Options{LineNumbers: true, ShowStats: true, TabWidth: 4})

	require.Len(t, out, 7)
	text := plain(out)
	require.Contains(t, text[0], "foo.go")
	require.Contains(t, text[0], "+2")
	require.Contains(t, text[0], "-1")
	require.Equal(t, th.Faint.Render("@@ -1,3 +1,4 @@ func main() {"), out[1])
	require.Contains(t, text[2], "context")
	require.Contains(t, text[3], "- old")
	require.Contains(t, text[4], "+ new")
	require.Contains(t, text[5], "+ extra")
	require.Contains(t, text[6], "more")

	require.Contains(t, out[3], th.Error.Render("-"))
	require.Contains(t, out[4], th.Success.Render("+"))
	require.Contains(t, out[2], th.Faint.Render("context"))
	require.NotContains(t, strings.Join(text, "\n"), "+++ foo.go")
	require.NotContains(t, strings.Join(text, "\n"), "--- foo.go")
	require.NotContains(t, strings.Join(text, "\n"), "edited foo.go")
}

func TestRenderEditHeaderWithoutHunks(t *testing.T) {
	f := diff.Parse("edited foo.go\n\n")
	require.Equal(t, "foo.go", f.Path)
	require.Empty(t, f.Lines)
	require.Equal(t, []string{"foo.go"}, diff.Render(&theme.Theme{}, f, 40, diff.Options{ShowStats: true}))
}

func TestRenderStatsCanBeDisabled(t *testing.T) {
	out := diff.Render(theme.New(true), sample(), 80, diff.Options{})
	require.Equal(t, "foo.go", plain(out)[0])
	require.NotContains(t, strings.Join(plain(out), "\n"), "+2")
}

func TestRenderPreviewTruncatesBody(t *testing.T) {
	th := theme.New(true)
	f := sample()

	full := diff.Render(th, f, 80, diff.Options{Preview: 0})
	require.Len(t, full, 7)

	truncated := diff.Render(th, f, 80, diff.Options{Preview: 3})
	require.Len(t, truncated, 5)
	require.Equal(t, th.Faint.Render("… 3 more lines"), truncated[4])
	require.Contains(t, plain(truncated)[1], "@@")

	one := diff.Render(th, f, 80, diff.Options{Preview: 5})
	require.Len(t, one, 7)
	require.Equal(t, th.Faint.Render("… 1 more line"), one[6])

	everything := diff.Render(th, f, 80, diff.Options{Preview: 20})
	require.Len(t, everything, 7)
}

func TestRenderEmptyAndNoColor(t *testing.T) {
	zero := &theme.Theme{}
	empty := diff.Parse("")
	require.Empty(t, empty.Path)
	require.Empty(t, empty.Lines)
	require.Zero(t, empty.Added)
	require.Zero(t, empty.Removed)
	require.Empty(t, diff.Render(zero, empty, 80, diff.Options{}))

	require.Empty(t, diff.Render(zero, sample(), 0, diff.Options{}))
	require.Empty(t, diff.Render(nil, empty, 40, diff.Options{}))

	out := diff.Render(zero, sample(), 80, diff.Options{LineNumbers: true, ShowStats: true})
	require.NotContains(t, strings.Join(out, "\n"), "\x1b[")
	require.Equal(t, "foo.go  +2 -1", plain(out)[0])
	require.Equal(t, "1 1   context", plain(out)[2])
	require.Equal(t, "2   - old", plain(out)[3])
	require.Equal(t, "  2 + new", plain(out)[4])
}

func TestRenderAlignsLineNumbers(t *testing.T) {
	f := diff.File{Path: "x.go", Lines: []diff.Line{
		{Kind: diff.Context, Text: "a", OldNo: 9, NewNo: 9, HasOld: true, HasNew: true},
		{Kind: diff.Add, Text: "b", NewNo: 10, HasNew: true},
	}}
	out := plain(diff.Render(&theme.Theme{}, f, 80, diff.Options{LineNumbers: true}))
	require.Equal(t, "x.go", out[0])
	require.Equal(t, " 9  9   a", out[1])
	require.Equal(t, "   10 + b", out[2])
}

func TestRenderExpandsTabs(t *testing.T) {
	f := diff.File{Lines: []diff.Line{
		{Kind: diff.Context, Text: "\tx", OldNo: 1, NewNo: 1, HasOld: true, HasNew: true},
	}}
	two := diff.Render(&theme.Theme{}, f, 40, diff.Options{TabWidth: 2})
	require.Equal(t, []string{"    x"}, two)

	eight := diff.Render(&theme.Theme{}, f, 40, diff.Options{TabWidth: 8})
	require.Equal(t, []string{"          x"}, eight)
	require.NotContains(t, strings.Join(eight, ""), "\t")
}

func TestRenderWidthIsNeverExceeded(t *testing.T) {
	f := diff.File{
		Path:    "wide/中文/" + strings.Repeat("dir/", 20) + "file.go",
		Added:   100,
		Removed: 12,
		Lines: []diff.Line{
			{Kind: diff.Hunk, Text: "@@ -1,2 +1,4 @@ " + strings.Repeat("context ", 30)},
			{Kind: diff.Context, Text: strings.Repeat("word ", 40), OldNo: 1, NewNo: 1, HasOld: true, HasNew: true},
			{Kind: diff.Add, Text: strings.Repeat("追加 ", 30), NewNo: 2, HasNew: true},
			{Kind: diff.Del, Text: "a\tb\t" + strings.Repeat("long", 30), OldNo: 2, HasOld: true},
			{Kind: diff.Meta, Text: "\\ No newline at end of file " + strings.Repeat("x", 60)},
		},
	}
	th := theme.New(true)
	for _, width := range []int{1, 2, 3, 8, 12, 20, 40, 80} {
		out := diff.Render(th, f, width, diff.Options{LineNumbers: true, ShowStats: true, TabWidth: 4})
		require.NotEmpty(t, out, "width %d", width)
		requireWidth(t, out, width)
		require.NotContains(t, strings.Join(out, ""), "\t")
	}
}

func TestRenderLongPathIsTruncated(t *testing.T) {
	f := diff.File{Path: strings.Repeat("dir/", 30) + "file.go", Added: 1}
	out := diff.Render(&theme.Theme{}, f, 12, diff.Options{ShowStats: true})
	require.Len(t, out, 1)
	requireWidth(t, out, 12)
	require.Contains(t, out[0], "…")
}

func TestRenderMetaAndHeader(t *testing.T) {
	th := theme.New(true)
	f := diff.File{Lines: []diff.Line{
		{Kind: diff.Meta, Text: "\\ No newline at end of file"},
		{Kind: diff.Header, Text: "rename from old.go"},
	}}
	out := diff.Render(th, f, 80, diff.Options{})
	require.Len(t, out, 2)
	require.Equal(t, th.Muted.Render("\\ No newline at end of file"), out[0])
	require.Equal(t, th.Faint.Render("rename from old.go"), out[1])
}

func TestKindString(t *testing.T) {
	require.Equal(t, "context", diff.Context.String())
	require.Equal(t, "add", diff.Add.String())
	require.Equal(t, "del", diff.Del.String())
	require.Equal(t, "hunk", diff.Hunk.String())
	require.Equal(t, "header", diff.Header.String())
	require.Equal(t, "meta", diff.Meta.String())
}
