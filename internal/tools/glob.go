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
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
}

func (glob) Spec() llm.ToolSpec {
	return spec[globArgs]("glob")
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
		return renderFailure("tool.arg.pattern_required", nil)
	}
	root, pattern, shown := t.ws.resolve(args.Path), args.Pattern, displayPath(args.Path)
	if filepath.IsAbs(pattern) {
		root, pattern = doublestar.SplitPattern(filepath.ToSlash(pattern))
		shown = root
	}
	if !doublestar.ValidatePattern(pattern) {
		return renderFailure("tool.arg.invalid_glob", map[string]any{"Glob": args.Pattern})
	}
	info, err := os.Stat(root)
	if err != nil {
		return pathFailure(err, "directory", shown)
	}
	if !info.IsDir() {
		return renderFailure("tool.workspace.not_directory", map[string]any{"Path": shown})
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
	return capped(matches, maxGlobFiles, text("tool.no_matches"), "file", "files")
}
