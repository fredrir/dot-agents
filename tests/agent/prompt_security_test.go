package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
)

func writeContext(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
}

func realPath(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	return real
}

func promptPaths(p agent.Prompt) []string {
	paths := make([]string, len(p.Files))
	for i, file := range p.Files {
		paths[i] = file.Path
	}
	return paths
}

func TestBuildPromptDiscoversConfigAndGitScopedAncestors(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o755))
	cwd := filepath.Join(repo, "a", "b", "c")
	config := t.TempDir()

	writeContext(t, filepath.Join(config, "AGENTS.md"), "config rules")
	writeContext(t, filepath.Join(repo, "AGENTS.md"), "repo rules")
	writeContext(t, filepath.Join(repo, "a", "AGENTS.md"), "a rules")
	writeContext(t, filepath.Join(repo, "a", "b", "CLAUDE.md"), "b rules")
	writeContext(t, filepath.Join(cwd, "AGENTS.md"), "c rules")

	p := agent.BuildPrompt(cwd, config, "kernel rules")
	repo, config, cwd = realPath(t, repo), realPath(t, config), realPath(t, cwd)

	require.Equal(t, []string{
		filepath.Join(config, "AGENTS.md"),
		filepath.Join(repo, "AGENTS.md"),
		filepath.Join(repo, "a", "AGENTS.md"),
		filepath.Join(repo, "a", "b", "CLAUDE.md"),
		filepath.Join(cwd, "AGENTS.md"),
	}, promptPaths(p))
	for _, want := range []string{"config rules", "repo rules", "a rules", "b rules", "c rules", "kernel rules"} {
		require.Contains(t, p.System, want)
	}
}

func TestBuildPromptStopsAtGitRoot(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o755))
	cwd := filepath.Join(repo, "sub")

	writeContext(t, filepath.Join(parent, "AGENTS.md"), "outside rules")
	writeContext(t, filepath.Join(repo, "AGENTS.md"), "repo rules")
	writeContext(t, filepath.Join(cwd, "AGENTS.md"), "cwd rules")

	p := agent.BuildPrompt(cwd, "", "")
	require.NotContains(t, p.System, "outside rules")
	require.Contains(t, p.System, "repo rules")
	require.Contains(t, p.System, "cwd rules")
	require.Len(t, p.Files, 2)
}

func TestBuildPromptStopsAtHomeWithoutGit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cwd := filepath.Join(home, "proj", "sub")

	writeContext(t, filepath.Join(home, "AGENTS.md"), "home rules")
	writeContext(t, filepath.Join(home, "proj", "AGENTS.md"), "proj rules")
	writeContext(t, filepath.Join(cwd, "AGENTS.md"), "cwd rules")

	p := agent.BuildPrompt(cwd, "", "")
	home, cwd = realPath(t, home), realPath(t, cwd)
	require.Equal(t, []string{
		filepath.Join(home, "AGENTS.md"),
		filepath.Join(home, "proj", "AGENTS.md"),
		filepath.Join(cwd, "AGENTS.md"),
	}, promptPaths(p))
}

func TestBuildPromptSkipsWorldWritableAncestors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	shared := filepath.Join(home, "shared")
	cwd := filepath.Join(shared, "work")

	writeContext(t, filepath.Join(home, "AGENTS.md"), "home rules")
	writeContext(t, filepath.Join(shared, "AGENTS.md"), "shared rules")
	writeContext(t, filepath.Join(cwd, "AGENTS.md"), "cwd rules")
	require.NoError(t, os.Chmod(shared, 0o777))

	p := agent.BuildPrompt(cwd, "", "")
	require.Contains(t, p.System, "home rules")
	require.NotContains(t, p.System, "shared rules")
	require.Contains(t, p.System, "cwd rules", "cwd is explicit and remains trusted")

	// A world-writable cwd is still the directory the user asked to work in.
	require.NoError(t, os.Chmod(cwd, 0o777))
	p = agent.BuildPrompt(cwd, "", "")
	require.Contains(t, p.System, "cwd rules")
}

func TestBuildPromptReadsOnlyCwdWithoutBoundary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	parent := t.TempDir()
	cwd := filepath.Join(parent, "project")

	writeContext(t, filepath.Join(parent, "AGENTS.md"), "parent rules")
	writeContext(t, filepath.Join(cwd, "AGENTS.md"), "cwd rules")

	p := agent.BuildPrompt(cwd, "", "")
	require.NotContains(t, p.System, "parent rules")
	require.Contains(t, p.System, "cwd rules")
	require.Len(t, p.Files, 1)
}

func TestBuildPromptRejectsContextSymlinkOutsideAllowedDirs(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o755))
	cwd := filepath.Join(repo, "sub")
	require.NoError(t, os.MkdirAll(cwd, 0o755))

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.md")
	writeContext(t, secret, "outside secret")
	require.NoError(t, os.Symlink(secret, filepath.Join(cwd, "AGENTS.md")))

	p := agent.BuildPrompt(cwd, "", "")
	require.NotContains(t, p.System, "outside secret")
	require.Empty(t, p.Files)
}

func TestBuildPromptAllowsContextSymlinkInsideTrustedTree(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o755))
	cwd := filepath.Join(repo, "sub")
	require.NoError(t, os.MkdirAll(cwd, 0o755))

	shared := filepath.Join(repo, "shared.md")
	writeContext(t, shared, "shared rules")
	require.NoError(t, os.Symlink(shared, filepath.Join(cwd, "AGENTS.md")))

	p := agent.BuildPrompt(cwd, "", "")
	require.Contains(t, p.System, "shared rules")
	require.Len(t, p.Files, 1)
	require.True(t, strings.HasSuffix(p.Files[0].Path, "AGENTS.md"))
}

func largeContextFile(marker string) string {
	var body strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&body, "%s line %d of a long instructions file\n", marker, i)
	}
	return body.String()
}

func TestBuildPromptCapsOneContextFile(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o755))
	writeContext(t, filepath.Join(repo, "AGENTS.md"), largeContextFile("repo"))

	p := agent.BuildPrompt(repo, "", "")
	require.Len(t, p.Files, 1)
	require.LessOrEqual(t, p.Files[0].Chars, int64(32<<10+160), "one file is capped at 32 KiB plus its marker")
	require.Contains(t, p.System, "file is larger than 32 KiB")
	require.NotContains(t, p.System, "repo line 2999 of")
	require.Equal(t, p.Files[0].Chars, int64(len(mustSection(t, p.System, p.Files[0].Path))), "Chars records what entered the prompt")
}

func TestBuildPromptCapsTotalContextBytes(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o755))
	cwd := filepath.Join(repo, "a", "b", "c")
	dirs := []string{repo, filepath.Join(repo, "a"), filepath.Join(repo, "a", "b"), cwd}
	for i, dir := range dirs {
		writeContext(t, filepath.Join(dir, "AGENTS.md"), largeContextFile(fmt.Sprintf("dir%d", i)))
	}

	p := agent.BuildPrompt(cwd, "", "")
	require.Len(t, p.Files, 3, "the fourth file no longer fits the 96 KiB budget")
	require.NotContains(t, p.System, "dir0 line 0", "the broadest file yields its budget to the specific ones")
	require.Contains(t, p.System, "dir1 line 0")
	require.Contains(t, p.System, "dir2 line 0")
	require.Contains(t, p.System, "dir3 line 0", "cwd instructions are the last to be dropped")
	require.Contains(t, p.System, "context file budget is used up")
	var total int64
	for _, file := range p.Files {
		total += file.Chars
	}
	require.LessOrEqual(t, total, int64(96<<10), "recorded context chars stay inside the total budget")
}

// mustSection returns the instructions section body for one path, so a test can
// compare the recorded Chars count with the text the model actually receives.
func mustSection(t *testing.T, system, path string) string {
	t.Helper()
	header := "## " + path + "\n"
	start := strings.Index(system, header)
	require.GreaterOrEqual(t, start, 0)
	body := system[start+len(header):]
	if end := strings.Index(body, "\n\n## "); end >= 0 {
		body = body[:end]
	}
	return body
}
