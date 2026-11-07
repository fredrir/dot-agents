package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func b2OpenExport(t *testing.T, model *app.Model) {
	t.Helper()
	_, _ = model.Update(b2KeyPress("ctrl+shift+e"))
	require.Equal(t, "Export transcript", model.Snapshot().ModalTitle)
}

func b2SetExportDestination(t *testing.T, model *app.Model, dir string) {
	t.Helper()
	b2Send(t, model, "down") // destination row
	b2Send(t, model, "ctrl+u")
	b2Type(t, model, dir)
}

func b2ExportFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		files = append(files, filepath.Join(dir, entry.Name()))
	}
	return files
}

func b2SingleExportFile(t *testing.T, dir, extension string) string {
	t.Helper()
	files := b2ExportFiles(t, dir)
	require.Len(t, files, 1, "one export file in %s", dir)
	require.Equal(t, extension, filepath.Ext(files[0]))
	return files[0]
}

func TestB2ExportDefaultDirectoryMarkdown(t *testing.T) {
	home := t.TempDir()
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Layout: paths.Layout{Home: home}, Cwd: t.TempDir(),
	})
	b2Size(t, model, 110, 30)
	b2OpenExport(t, model)
	b2RunPrefs(t, model, b2Send(t, model, "enter"))

	dir := filepath.Join(home, "exports")
	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	file := b2SingleExportFile(t, dir, ".md")
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(content), "# conversation")
	require.Equal(t, os.FileMode(0o600), b2FileMode(t, file))
	require.Contains(t, b2PlainView(model), "✓ wrote")

	b2Send(t, model, "esc")
	require.Equal(t, 0, model.ModalDepth())
}

func b2FileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Mode().Perm()
}

func TestB2ExportTextAndHTMLFormats(t *testing.T) {
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 110, 30)

	textDir := t.TempDir()
	b2OpenExport(t, model)
	b2Send(t, model, "right") // plain text
	b2SetExportDestination(t, model, textDir)
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	textFile := b2SingleExportFile(t, textDir, ".txt")
	content, err := os.ReadFile(textFile)
	require.NoError(t, err)
	require.Contains(t, string(content), "conversation\n============")
	b2Send(t, model, "esc")

	htmlDir := t.TempDir()
	b2OpenExport(t, model)
	b2Send(t, model, "right")
	b2Send(t, model, "right") // HTML
	b2SetExportDestination(t, model, htmlDir)
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	htmlFile := b2SingleExportFile(t, htmlDir, ".html")
	content, err = os.ReadFile(htmlFile)
	require.NoError(t, err)
	require.Contains(t, string(content), "<!DOCTYPE html>")
	require.Contains(t, string(content), "<title>conversation</title>")
	require.False(t, strings.Contains(string(content), "\x1b"), "HTML never contains ANSI escapes")
}

func TestB2ExportExplicitFilePath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "report.md")
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 110, 30)
	b2OpenExport(t, model)
	b2SetExportDestination(t, model, target)
	b2RunPrefs(t, model, b2Send(t, model, "enter"))

	require.FileExists(t, target)
	content, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Contains(t, string(content), "# conversation")
	require.Equal(t, os.FileMode(0o600), b2FileMode(t, target))
	// No generated sibling appeared next to the explicit file.
	require.Len(t, b2ExportFiles(t, dir), 1)
}

func TestB2ExportIncludeTogglesReflectPreferences(t *testing.T) {
	display := prefs.Defaults()
	display.Thinking = true
	display.Tools = true
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Prefs: &display, Layout: paths.Layout{Home: t.TempDir()},
	})
	b2Size(t, model, 110, 30)
	b2OpenExport(t, model)
	view := b2PlainView(model)
	require.Contains(t, view, "Include thinking")
	require.Regexp(t, "Include thinking\\s+on", view)
	require.Regexp(t, "Include tools\\s+on", view)

	b2Send(t, model, "down")
	b2Send(t, model, "down") // thinking row
	b2Send(t, model, "space")
	b2Send(t, model, "down") // tools row
	b2Send(t, model, "space")
	view = b2PlainView(model)
	require.Regexp(t, "Include thinking\\s+off", view)
	require.Regexp(t, "Include tools\\s+off", view)
}

func TestB2ExportErrorsStayVisible(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o600))
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 110, 30)

	b2OpenExport(t, model)
	b2SetExportDestination(t, model, filepath.Join(blocker, "nested"))
	b2RunPrefs(t, model, b2Send(t, model, "enter"))

	require.Equal(t, 1, model.ModalDepth(), "a failed export keeps the dialog open")
	view := b2PlainView(model)
	require.Contains(t, view, "✗")
	require.Contains(t, view, "blocker")
	found := false
	for _, issue := range model.Issues() {
		if strings.Contains(issue.Text, "transcript could not be exported") {
			found = true
			require.True(t, issue.Retryable)
		}
	}
	require.True(t, found)

	// An empty destination is rejected before touching the filesystem. The
	// destination row is still selected after the failed write.
	b2Send(t, model, "ctrl+u")
	b2Send(t, model, "enter")
	require.Equal(t, 1, model.ModalDepth())
	require.Contains(t, b2PlainView(model), "choose a destination directory")
}
