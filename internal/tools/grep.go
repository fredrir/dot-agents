package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	maxGrepMatches = 200
	// maxGrepLineRunes bounds one matching line. A grep hit is a pointer, not
	// the line itself; the model can read the file when it needs more.
	maxGrepLineRunes = 400
	maxScanLineSize  = 16 << 20
)

type grep struct{ ws Workspace }

type grepArgs struct {
	Pattern    string `json:"pattern" jsonschema:"Regular expression to search for"`
	Path       string `json:"path,omitempty" jsonschema:"File or directory to search, default the working directory"`
	Glob       string `json:"glob,omitempty" jsonschema:"Only search files matching this glob, such as *.go or src/**/*.ts"`
	IgnoreCase bool   `json:"ignore_case,omitempty" jsonschema:"Match case-insensitively"`
}

func (grep) Spec() llm.ToolSpec {
	return spec[grepArgs]("grep", "Search file contents with a regular expression. "+
		"Respects .gitignore and skips binary files. Returns matching lines as path:line:text, "+
		"with paths relative to the search path, up to 200 matches.")
}

func (grep) Label(raw json.RawMessage) string {
	return label(raw, func(args grepArgs) string { return subject(args.Pattern, args.Path) })
}

func (t grep) Run(ctx context.Context, raw json.RawMessage) Result {
	args, err := decode[grepArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	if args.Pattern == "" {
		return Failure("pattern required")
	}
	if args.Glob != "" && !doublestar.ValidatePattern(args.Glob) {
		return Failure("invalid glob: %s", args.Glob)
	}
	root := t.ws.resolve(args.Path)
	info, err := os.Stat(root)
	if err != nil {
		return pathFailure(err, "path", displayPath(args.Path))
	}
	dir, target := root, "."
	if !info.IsDir() {
		dir, target = filepath.Dir(root), filepath.Base(root)
	}
	var matches []string
	if rg, lookErr := exec.LookPath("rg"); lookErr == nil {
		matches, err = ripgrep(ctx, rg, dir, target, args)
	} else {
		matches, err = scan(ctx, dir, target, args)
	}
	if err != nil {
		return Failure("%v", err)
	}
	return t.result(matches)
}

// result joins matches under the workspace model-facing cap, so a broad grep
// spills instead of sending thousands of lines to the model.
func (t grep) result(matches []string) Result {
	if len(matches) == 0 {
		return Result{Text: "no matches", Summary: plural(0, "match", "matches")}
	}
	lines := make([]string, 0, min(len(matches), maxGrepMatches))
	for _, match := range matches[:min(len(matches), maxGrepMatches)] {
		lines = append(lines, truncateLineAt(match, maxGrepLineRunes))
	}
	text := strings.Join(lines, "\n")
	summary := plural(len(matches), "match", "matches")
	if len(matches) > maxGrepMatches {
		text += fmt.Sprintf("\n\n[truncated at %d matches]", maxGrepMatches)
		summary = fmt.Sprintf("%d+ matches", maxGrepMatches)
	}
	return Result{Text: t.ws.capOutput("grep", text), Summary: summary}
}

func ripgrep(ctx context.Context, rg, dir, target string, args grepArgs) ([]string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	flags := []string{
		"--line-number", "--no-heading", "--with-filename", "--color", "never",
		"--hidden", "--no-require-git", "--glob", "!.git", "--sort", "path",
		"--max-columns", strconv.Itoa(maxGrepLineRunes), "--max-columns-preview",
	}
	if args.IgnoreCase {
		flags = append(flags, "-i")
	}
	if args.Glob != "" {
		flags = append(flags, "--glob", args.Glob)
	}
	flags = append(flags, "--regexp", args.Pattern, "--", target)

	cmd := exec.CommandContext(ctx, rg, flags...)
	cmd.Dir = dir
	cmd.Env = toolEnvironment()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start rg: %w", err)
	}
	var matches []string
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, maxScanLineSize)
	for len(matches) <= maxGrepMatches && lines.Scan() {
		matches = append(matches, strings.TrimPrefix(lines.Text(), "./"))
	}
	if len(matches) > maxGrepMatches {
		cancel()
		_ = cmd.Wait()
		return matches, nil
	}
	err = cmd.Wait()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return matches, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return nil, nil
	case len(matches) > 0:
		return matches, nil
	case stderr.Len() > 0:
		return nil, errors.New(strings.TrimSpace(stderr.String()))
	default:
		return nil, fmt.Errorf("rg: %w", err)
	}
}

func scan(ctx context.Context, dir, target string, args grepArgs) ([]string, error) {
	pattern := args.Pattern
	if args.IgnoreCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid pattern: %w", err)
	}
	files := []string{filepath.Join(dir, target)}
	if target == "." {
		if files, err = walkFiles(ctx, dir); err != nil {
			return nil, err
		}
	}
	var matches []string
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := relative(dir, file)
		if target == "." && args.Glob != "" && !globMatch(args.Glob, rel) {
			continue
		}
		matches = scanFile(file, rel, re, matches)
		if len(matches) > maxGrepMatches {
			break
		}
	}
	return matches, nil
}

func scanFile(file, rel string, re *regexp.Regexp, matches []string) []string {
	handle, err := os.Open(file)
	if err != nil {
		return matches
	}
	defer func() { _ = handle.Close() }()
	reader := bufio.NewReader(handle)
	if head, _ := reader.Peek(binarySniffBytes); isBinary(head) {
		return matches
	}
	lines := bufio.NewScanner(reader)
	lines.Buffer(nil, maxScanLineSize)
	for number := 1; lines.Scan() && len(matches) <= maxGrepMatches; number++ {
		if line := lines.Text(); re.MatchString(line) {
			matches = append(matches, fmt.Sprintf("%s:%d:%s", rel, number, truncateLineAt(line, maxGrepLineRunes)))
		}
	}
	return matches
}

func globMatch(pattern, rel string) bool {
	if !strings.Contains(pattern, "/") {
		rel = path.Base(rel)
	}
	return doublestar.MatchUnvalidated(pattern, rel)
}
