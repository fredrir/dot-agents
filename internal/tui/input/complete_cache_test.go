package input

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func newCacheTestModel(t *testing.T) (*Model, *time.Time) {
	t.Helper()
	m := New(theme.New(true))
	m.SetWidth(60)
	now := time.Unix(1_700_000_000, 0)
	m.compCache.now = func() time.Time { return now }
	return &m, &now
}

func writeCacheTestFile(tb testing.TB, path, content string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		tb.Fatal(err)
	}
}

func completionNames(m *Model) []string {
	items := m.Completions()
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Name
	}
	return names
}

func hasCompletionName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func TestCompletionCacheTTL(t *testing.T) {
	dir := t.TempDir()
	writeCacheTestFile(t, filepath.Join(dir, "alpha.txt"), "a")
	m, clock := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./")
	if names := completionNames(m); !hasCompletionName(names, "alpha.txt") {
		t.Fatalf("initial completions = %v", names)
	}

	writeCacheTestFile(t, filepath.Join(dir, "beta.txt"), "b")
	m.SetValue("./")
	if names := completionNames(m); hasCompletionName(names, "beta.txt") {
		t.Fatalf("listing should be cached within the TTL: %v", names)
	}

	*clock = clock.Add(completionCacheTTL + time.Second)
	m.SetValue("./")
	if names := completionNames(m); !hasCompletionName(names, "beta.txt") {
		t.Fatalf("listing should refresh after the TTL: %v", names)
	}
}

func TestCompletionCacheMissingDir(t *testing.T) {
	dir := t.TempDir()
	m, clock := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./gone/")
	if names := completionNames(m); len(names) != 0 {
		t.Fatalf("missing dir completions = %v", names)
	}

	missing := filepath.Clean(filepath.Join(dir, "gone"))
	cached, ok := m.compCache.get(missing)
	if !ok || cached.err == nil {
		t.Fatalf("missing dir error not cached: ok=%v err=%v", ok, cached.err)
	}

	writeCacheTestFile(t, filepath.Join(missing, "late.txt"), "l")
	m.SetValue("./gone/")
	if names := completionNames(m); len(names) != 0 {
		t.Fatalf("cached failure should persist within the TTL: %v", names)
	}

	*clock = clock.Add(2 * completionCacheTTL)
	m.SetValue("./gone/")
	if names := completionNames(m); !hasCompletionName(names, "late.txt") {
		t.Fatalf("listing should refresh after the TTL: %v", names)
	}
}

func TestCompletionCacheBounds(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < completionCacheDirs+4; i++ {
		writeCacheTestFile(t, filepath.Join(root, fmt.Sprintf("d%02d", i), "file.txt"), "")
	}
	m, _ := newCacheTestModel(t)
	m.SetCwd(root)
	for i := 0; i < completionCacheDirs+4; i++ {
		m.SetValue(fmt.Sprintf("./d%02d/", i))
		if names := completionNames(m); !hasCompletionName(names, "file.txt") {
			t.Fatalf("d%02d completions = %v", i, names)
		}
	}
	if got := len(m.compCache.dirs); got != completionCacheDirs {
		t.Fatalf("cached dirs = %d, want %d", got, completionCacheDirs)
	}
	if got := len(m.compCache.order); got != completionCacheDirs {
		t.Fatalf("cache order = %d, want %d", got, completionCacheDirs)
	}
}

func TestCompletionCacheEntryLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < completionScanLimit+40; i++ {
		writeCacheTestFile(t, filepath.Join(dir, fmt.Sprintf("f%04d.txt", i)), "")
	}
	m, _ := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./f")
	m.Completions()

	cached, ok := m.compCache.get(filepath.Clean(dir))
	if !ok {
		t.Fatal("directory not cached")
	}
	if got := len(cached.entries); got != completionScanLimit {
		t.Fatalf("cached entries = %d, want %d", got, completionScanLimit)
	}
}

func TestCompletionCacheIgnoresBuildDirs(t *testing.T) {
	dir := t.TempDir()
	writeCacheTestFile(t, filepath.Join(dir, ".git", "config"), "")
	writeCacheTestFile(t, filepath.Join(dir, "node_modules", "dep.js"), "")
	writeCacheTestFile(t, filepath.Join(dir, "keep.txt"), "")
	m, _ := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./")
	if names := completionNames(m); !hasCompletionName(names, "keep.txt") {
		t.Fatalf("completions = %v", names)
	}

	cached, ok := m.compCache.get(filepath.Clean(dir))
	if !ok {
		t.Fatal("directory not cached")
	}
	for _, entry := range cached.entries {
		if entry.name == ".git" || entry.name == "node_modules" {
			t.Fatalf("build dir cached: %+v", cached.entries)
		}
	}
}

func TestCompletionMemoServesRepeatedQueries(t *testing.T) {
	dir := t.TempDir()
	writeCacheTestFile(t, filepath.Join(dir, "alpha.txt"), "a")
	m, _ := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./al")
	if names := completionNames(m); !hasCompletionName(names, "alpha.txt") {
		t.Fatalf("initial completions = %v", names)
	}

	cached, ok := m.compCache.get(filepath.Clean(dir))
	if !ok {
		t.Fatal("directory not cached")
	}
	cached.entries = nil
	if names := completionNames(m); !hasCompletionName(names, "alpha.txt") {
		t.Fatalf("memo should serve a repeated query: %v", names)
	}
}

func TestCompletionHomeResolvedLazily(t *testing.T) {
	home := t.TempDir()
	writeCacheTestFile(t, filepath.Join(home, "beta.txt"), "b")
	m, _ := newCacheTestModel(t)
	t.Setenv("HOME", home)
	m.SetValue("~/be")
	if names := completionNames(m); !hasCompletionName(names, "beta.txt") {
		t.Fatalf("home completions = %v", names)
	}
	if m.home != home || !m.homeSet {
		t.Fatalf("home cache = %q set=%v, want %q", m.home, m.homeSet, home)
	}
}

func TestCompletionSkipsStatForUnmatchedSymlinks(t *testing.T) {
	dir := t.TempDir()
	writeCacheTestFile(t, filepath.Join(dir, "alpha.txt"), "a")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), filepath.Join(dir, "broken")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	m, _ := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./al")
	if names := completionNames(m); !hasCompletionName(names, "alpha.txt") {
		t.Fatalf("completions = %v", names)
	}
	cached, ok := m.compCache.get(filepath.Clean(dir))
	if !ok {
		t.Fatal("directory not cached")
	}
	for _, entry := range cached.entries {
		if entry.name == "broken" && entry.resolved {
			t.Fatal("unmatched symlink should not be stat'ed")
		}
	}
}

func BenchmarkComputeCompletionCachedScan(b *testing.B) {
	m := benchmarkComposer(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.compCache.last = completionMemo{}
		m.computeCompletion()
	}
}

func BenchmarkComputeCompletionColdScan(b *testing.B) {
	m := benchmarkComposer(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.compCache.clear()
		m.computeCompletion()
	}
}

func BenchmarkCompletionKeystroke(b *testing.B) {
	m := benchmarkComposer(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
}

func benchmarkComposer(b *testing.B) *Model {
	b.Helper()
	dir := b.TempDir()
	for i := 0; i < 1000; i++ {
		writeCacheTestFile(b, filepath.Join(dir, fmt.Sprintf("file%04d.txt", i)), "")
	}
	m := New(theme.New(true))
	m.SetWidth(60)
	m.SetCwd(dir)
	m.SetValue("./")
	if len(m.Completions()) == 0 {
		b.Fatal("no completions")
	}
	return &m
}

func TestMatchStreamsBeyondCachedPrefix(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < completionScanLimit+88; i++ {
		writeCacheTestFile(t, filepath.Join(dir, fmt.Sprintf("aaa%04d.txt", i)), "")
	}
	writeCacheTestFile(t, filepath.Join(dir, "zzz-late.txt"), "")
	writeCacheTestFile(t, filepath.Join(dir, ".zzz-hidden"), "")

	m, _ := newCacheTestModel(t)
	m.SetCwd(dir)
	m.SetValue("./")
	if len(m.Completions()) == 0 {
		t.Fatal("no completions")
	}
	cached, ok := m.compCache.get(filepath.Clean(dir))
	if !ok {
		t.Fatal("directory not cached")
	}
	if cached.complete {
		t.Fatalf("%d entries should exceed the %d-entry cache", completionScanLimit+89, completionScanLimit)
	}
	cached.entries = nil
	cached.scanned = 0

	matched, err := m.compCache.match(filepath.Clean(dir), "zzz", false, completionLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(matched) != 1 || matched[0].name != "zzz-late.txt" {
		t.Fatalf("tail matches = %+v", matched)
	}
	matched, err = m.compCache.match(filepath.Clean(dir), ".zzz", true, completionLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(matched) != 1 || matched[0].name != ".zzz-hidden" {
		t.Fatalf("hidden tail matches = %+v", matched)
	}
}

func TestScanDirTailSkipsConsumedEntries(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 200; i++ {
		writeCacheTestFile(t, filepath.Join(dir, fmt.Sprintf("aaa%04d.txt", i)), "")
	}
	writeCacheTestFile(t, filepath.Join(dir, "zzz-late.txt"), "")

	file, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := file.ReadDir(1000)
	_ = file.Close()
	if err != nil && len(raw) == 0 {
		t.Fatal(err)
	}
	index := -1
	for i, entry := range raw {
		if entry.Name() == "zzz-late.txt" {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatal("zzz-late.txt not in the directory listing")
	}

	file, err = os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	matched, err := scanDirTail(file, index, "zzz", false, nil, completionLimit)
	_ = file.Close()
	if err != nil || len(matched) != 1 || matched[0].name != "zzz-late.txt" {
		t.Fatalf("tail at %d = %+v, %v", index, matched, err)
	}

	file, err = os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	matched, err = scanDirTail(file, index+1, "zzz", false, nil, completionLimit)
	_ = file.Close()
	if err != nil || len(matched) != 0 {
		t.Fatalf("tail after %d = %+v, %v", index+1, matched, err)
	}
}

func largeValueComposer(tb testing.TB, dir, token string) *Model {
	tb.Helper()
	const (
		lines = 9999
		width = 100
	)
	var builder strings.Builder
	line := strings.Repeat("a", width) + "\n"
	builder.Grow(lines*len(line) + len(token))
	for range lines {
		builder.WriteString(line)
	}
	builder.WriteString(token)
	m := New(theme.New(true))
	m.SetWidth(120)
	m.SetCwd(dir)
	m.SetValue(builder.String())
	return &m
}

func BenchmarkComputeCompletionLargeValue(b *testing.B) {
	dir := b.TempDir()
	for i := 0; i < 1000; i++ {
		writeCacheTestFile(b, filepath.Join(dir, fmt.Sprintf("file%04d.txt", i)), "")
	}
	m := largeValueComposer(b, dir, "./file")
	m.computeCompletion()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.compCache.last = completionMemo{}
		m.computeCompletion()
	}
}

func BenchmarkComputeCompletionMidTokenLargeValue(b *testing.B) {
	dir := b.TempDir()
	for i := 0; i < 1000; i++ {
		writeCacheTestFile(b, filepath.Join(dir, fmt.Sprintf("file%04d.txt", i)), "")
	}
	m := largeValueComposer(b, dir, "./file")
	for range 4 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	m.computeCompletion()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.compCache.last = completionMemo{}
		m.computeCompletion()
	}
}
