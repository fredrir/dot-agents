package input_test

// Large-composer completion checks: latency is asserted through allocation
// counts, not wall-clock time, so the test is stable on slow machines.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/tui/input"
)

// largeComposerWithToken returns a composer with ~1 MiB across the textarea's
// maximum of 10000 logical lines, the last of which holds token.
func largeComposerWithToken(t *testing.T, value string) *input.Model {
	t.Helper()
	const (
		lines = 9999
		width = 100
	)
	var builder strings.Builder
	builder.Grow(lines*(width+1) + len(value))
	line := strings.Repeat("a", width) + "\n"
	for i := 0; i < lines; i++ {
		builder.WriteString(line)
	}
	builder.WriteString(value)
	m := newModel(t)
	m.SetWidth(120)
	m.SetValue(builder.String())
	return m
}

func TestCompletionLargeComposerAllocations(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha.txt"), "x")
	m := largeComposerWithToken(t, "./alpha.txt")
	m.SetCwd(dir)

	// Cursor in the middle of the token: token extraction must stay on the
	// last line, not rebuild the 1 MiB value or split it into 10k lines.
	moveLeft(t, m, 4) // after "./alpha"
	if !m.CompletionOpen() {
		t.Fatal("completion should open for a path token")
	}
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./alpha.txt") {
		t.Fatalf("completions = %v", paths)
	}
	if allocs := testing.AllocsPerRun(50, func() { m.Completions() }); allocs > 4 {
		t.Fatalf("large-composer Completions allocates %.0f objects per call, want <= 4", allocs)
	}

	// The empty-match path (no candidates) is equally allocation-free.
	none := largeComposerWithToken(t, "./zzz-none")
	none.SetCwd(dir)
	none.Complete()
	if allocs := testing.AllocsPerRun(50, func() { none.Complete() }); allocs > 2 {
		t.Fatalf("large-composer Complete allocates %.0f objects per call, want <= 2", allocs)
	}

	// Accepting mid-token replaces the whole token on the last line and
	// keeps the rest of the value intact.
	accept := largeComposerWithToken(t, "./alpha.txt")
	accept.SetCwd(dir)
	moveLeft(t, accept, 4) // after "./alpha"
	if !accept.Complete() {
		t.Fatal("mid-token Complete returned false")
	}
	if !strings.HasSuffix(accept.Value(), "\n./alpha.txt") {
		got := accept.Value()
		t.Fatalf("mid-token value suffix = %q", got[len(got)-20:])
	}
	if !strings.HasPrefix(accept.Value(), strings.Repeat("a", 100)+"\n") {
		t.Fatal("large value prefix changed")
	}
}
