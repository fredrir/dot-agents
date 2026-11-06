package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/fredrir/dot-agents/internal/llm"
)

const maxGlobFiles = 500

type glob struct{ ws Workspace }

type globArgs struct {
	Pattern string `json:"pattern" jsonschema:"Glob pattern such as **/*.go or src/*.{ts,tsx}"`
	Path    string `json:"path,omitempty" jsonschema:"Directory to search, default the working directory"`
}

func (glob) Spec() llm.ToolSpec {
	return spec[globArgs]("glob", "Find files whose path relative to the search directory matches a glob pattern. "+
		"Supports ** for any number of directories and {a,b} alternatives. "+
		"Respects .gitignore. Returns sorted paths, up to 500.")
}

func (glob) Label(raw json.RawMessage) string {
	return label(raw, func(args globArgs) string { return subject(args.Pattern, args.Path) })
}

func (t glob) Run(ctx context.Context, raw json.RawMessage) Result {
	args, err := decode[globArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	if args.Pattern == "" {
		return Failure("pattern required")
	}
	root, pattern, shown := t.ws.resolve(args.Path), args.Pattern, displayPath(args.Path)
	if filepath.IsAbs(pattern) {
		root, pattern = doublestar.SplitPattern(filepath.ToSlash(pattern))
		shown = root
	}
	if !doublestar.ValidatePattern(pattern) {
		return Failure("invalid glob: %s", args.Pattern)
	}
	info, err := os.Stat(root)
	if err != nil {
		return pathFailure(err, "directory", shown)
	}
	if !info.IsDir() {
		return Failure("not a directory: %s", shown)
	}
	files, err := walkFiles(ctx, root)
	if err != nil {
		return Failure("%v", err)
	}
	var matches []string
	for _, file := range files {
		if rel := relative(root, file); doublestar.MatchUnvalidated(pattern, rel) {
			matches = append(matches, rel)
		}
	}
	return capped(matches, maxGlobFiles, "no matches", "file", "files")
}
