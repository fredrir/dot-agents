package input_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// benchDirFiles is the number of files benchDir creates.
const benchDirFiles = 1000

// benchDir creates a directory with benchDirFiles files named file0000.txt .. fileNNNN.txt.
func benchDir(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	for i := 0; i < benchDirFiles; i++ {
		path := filepath.Join(dir, fmt.Sprintf("file%04d.txt", i))
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	return dir
}

// benchComposer returns a composer whose completion token is value.
func benchComposer(b *testing.B, dir, value string) *input.Model {
	b.Helper()
	m := input.New(theme.New(true))
	m.SetWidth(60)
	m.SetCwd(dir)
	m.SetValue(value)
	m.CloseCompletion()
	return &m
}

// BenchmarkCompletionsCold measures a first completion in a directory: the
// listing is read from disk on every iteration.
func BenchmarkCompletionsCold(b *testing.B) {
	dir := benchDir(b)
	m := benchComposer(b, dir, "./")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.SetCwd(dir) // drops cached listings
		m.Completions()
	}
}

// BenchmarkCompletionsWarm measures a repeated completion: token and listing
// are memoized, so nothing is read from disk.
func BenchmarkCompletionsWarm(b *testing.B) {
	dir := benchDir(b)
	m := benchComposer(b, dir, "./")
	m.Completions() // prime the cache
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Completions()
	}
}

// BenchmarkCompletionsLongToken measures a long token that matches nothing in
// a large directory, cold on every iteration.
func BenchmarkCompletionsLongToken(b *testing.B) {
	dir := benchDir(b)
	m := benchComposer(b, dir, "./"+strings.Repeat("x", 200))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.SetCwd(dir)
		m.Completions()
	}
}
