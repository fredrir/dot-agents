package prefs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestMissingFileReturnsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "display.json")
	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.Defaults(), got)
	require.Equal(t, prefs.ThemeAuto, got.Theme)
	require.Zero(t, got.Width)
	require.False(t, got.Compact)
	require.False(t, got.ReducedMotion)
	require.False(t, got.Thinking)
	require.False(t, got.Tools)
	require.True(t, got.Notifications)
	require.True(t, got.Mouse)
	require.True(t, got.AltScreen)
	require.False(t, got.ScreenReader)
	require.Nil(t, got.Keybindings)
	require.NoFileExists(t, path)
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "deeper", "display.json")
	want := prefs.Display{
		Theme:         prefs.ThemeDark,
		Width:         120,
		Compact:       true,
		ReducedMotion: true,
		Thinking:      true,
		Tools:         true,
		Notifications: false,
		Mouse:         true,
		AltScreen:     false,
		ScreenReader:  true,
		Keybindings: map[string][]string{
			"send":   {"ctrl+enter"},
			"search": {},
		},
	}
	require.NoError(t, prefs.Save(path, want))

	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, want, got)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "preferences are private")

	dirInfo, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm(), "preferences directory is private")
}

func TestRoundTripPreservesEmptyKeybindingsMap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display.json")
	want := prefs.Defaults()
	want.Keybindings = map[string][]string{}
	require.NoError(t, prefs.Save(path, want))

	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.NotNil(t, got.Keybindings)
	require.Empty(t, got.Keybindings)
}

func TestSaveOverwritesAtomicallyAndTightensMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "display.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"theme":"light","width":80}`), 0o644))

	first := prefs.Defaults()
	first.Theme = prefs.ThemeLight
	first.Width = 100
	require.NoError(t, prefs.Save(path, first))

	second := prefs.Defaults()
	second.Theme = prefs.ThemeDark
	second.Width = 140
	second.Compact = true
	require.NoError(t, prefs.Save(path, second))

	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, second, got)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "temporary files are cleaned up: %v", entries)
	require.Equal(t, "display.json", entries[0].Name())
	require.NotContains(t, entries[0].Name(), ".tmp")
}

func TestFailedSaveLeavesExistingFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "display.json")
	require.NoError(t, prefs.Save(path, prefs.Defaults()))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	invalid := prefs.Defaults()
	invalid.Theme = "neon"
	require.Error(t, prefs.Save(path, invalid))

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)

	// Validation happens before the parent directory is created.
	missing := filepath.Join(dir, "not-created", "display.json")
	require.Error(t, prefs.Save(missing, invalid))
	require.NoDirExists(t, filepath.Dir(missing))
}

func TestFailedSaveCleansUpTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "display.json")
	require.NoError(t, os.Mkdir(target, 0o700))

	require.Error(t, prefs.Save(target, prefs.Defaults()))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the target directory remains: %v", entries)
	require.Equal(t, "display.json", entries[0].Name())
}

func TestLoadClampsWidthAndNormalizesTheme(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantTheme string
		wantWidth int
	}{
		{"below minimum", `{"theme":"DARK","width":10}`, prefs.ThemeDark, prefs.MinWidth},
		{"minimum", `{"theme":"light","width":60}`, prefs.ThemeLight, 60},
		{"zero means auto", `{"theme":"auto","width":0}`, prefs.ThemeAuto, 0},
		{"maximum", `{"theme":"auto","width":200}`, prefs.ThemeAuto, 200},
		{"above maximum", `{"theme":"auto","width":999}`, prefs.ThemeAuto, prefs.MaxWidth},
		{"negative clamps to minimum", `{"theme":"auto","width":-5}`, prefs.ThemeAuto, prefs.MinWidth},
		{"theme whitespace and case", `{"theme":"  LiGhT  "}`, prefs.ThemeLight, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "display.json")
			writeFile(t, path, tc.content)
			got, err := prefs.Load(path)
			require.NoError(t, err)
			require.Equal(t, tc.wantTheme, got.Theme)
			require.Equal(t, tc.wantWidth, got.Width)
		})
	}
}

func TestLoadMergesDefaultsForAbsentFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display.json")
	writeFile(t, path, `{"theme":"dark"}`)
	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.Display{Theme: prefs.ThemeDark, Notifications: true, Mouse: true, AltScreen: true}, got)

	writeFile(t, path, `{}`)
	got, err = prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.Defaults(), got)

	writeFile(t, path, `null`)
	got, err = prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.Defaults(), got)
}

func TestLoadIgnoresUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display.json")
	writeFile(t, path, `{
		"theme": "dark",
		"width": 100,
		"compact": true,
		"futureSetting": {"nested": [1, 2, 3]},
		"keybindings": {"send": ["ctrl+enter"]}
	}`)

	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.ThemeDark, got.Theme)
	require.Equal(t, 100, got.Width)
	require.True(t, got.Compact)
	require.Equal(t, map[string][]string{"send": {"ctrl+enter"}}, got.Keybindings)
	require.True(t, got.Notifications, "absent booleans keep the default")
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"unknown theme", `{"theme":"neon"}`, `theme "neon"`},
		{"empty theme", `{"theme":""}`, `theme ""`},
		{"theme wrong type", `{"theme":7}`, "cannot unmarshal"},
		{"width wrong type", `{"width":"wide"}`, "cannot unmarshal"},
		{"width fraction", `{"width":100.5}`, "cannot unmarshal"},
		{"boolean wrong type", `{"compact":"yes"}`, "cannot unmarshal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "display.json")
			writeFile(t, path, tc.content)
			got, err := prefs.Load(path)
			require.Error(t, err)
			require.Equal(t, prefs.Display{}, got)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoadRejectsCorruptJSON(t *testing.T) {
	for _, content := range []string{"{", "", "[]", `{"theme":"dark"}{"theme":"light"}`, "not json"} {
		t.Run(strings.ReplaceAll(content, "/", "_"), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "display.json")
			writeFile(t, path, content)
			_, err := prefs.Load(path)
			require.Error(t, err)
			require.Contains(t, err.Error(), "prefs:")
		})
	}
}

func TestSaveValidatesAndNormalizes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "display.json")

	display := prefs.Defaults()
	display.Theme = "DARK"
	display.Width = 1
	require.NoError(t, prefs.Save(path, display))

	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.ThemeDark, got.Theme)
	require.Equal(t, prefs.MinWidth, got.Width)

	display.Width = 500
	require.NoError(t, prefs.Save(path, display))
	got, err = prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.MaxWidth, got.Width)
}

func TestSaveRejectsInvalidTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display.json")
	display := prefs.Defaults()
	display.Theme = ""
	require.Error(t, prefs.Save(path, display))
	require.NoFileExists(t, path)
}

func TestValidate(t *testing.T) {
	display, err := prefs.Validate(prefs.Display{Theme: " LIGHT ", Width: 30})
	require.NoError(t, err)
	require.Equal(t, prefs.ThemeLight, display.Theme)
	require.Equal(t, prefs.MinWidth, display.Width)

	_, err = prefs.Validate(prefs.Display{Theme: "solarized", Width: 100})
	require.Error(t, err)
	require.Contains(t, err.Error(), "solarized")
}

func TestEmptyPathIsRejected(t *testing.T) {
	_, err := prefs.Load("")
	require.Error(t, err)
	require.Contains(t, err.Error(), "empty path")

	require.Error(t, prefs.Save("", prefs.Defaults()))
}

func TestSaveWritesReadableJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display.json")
	require.NoError(t, prefs.Save(path, prefs.Defaults()))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "\"theme\": \"auto\"")
	require.Contains(t, string(raw), "\"notifications\": true")
	require.Contains(t, string(raw), "\"mouse\": true")
	require.Contains(t, string(raw), "\"altScreen\": true")
	require.Contains(t, string(raw), "\"screenReader\": false")
	require.True(t, strings.HasSuffix(string(raw), "\n"), "file ends with a newline")
}
