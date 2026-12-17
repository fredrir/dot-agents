package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fredrir/dot-agents/internal/atomicfile"
	"github.com/fredrir/dot-agents/internal/llm"
)

type write struct{ ws Workspace }

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (write) Spec() llm.ToolSpec {
	return spec[writeArgs]("write")
}

func (write) Label(raw json.RawMessage) string {
	return label(raw, func(args writeArgs) string { return args.Path })
}

func (t write) Run(ctx context.Context, raw json.RawMessage) Result {
	args, err := decode[writeArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	if args.Path == "" {
		return renderFailure("tool.arg.path_required", nil)
	}
	if err := ctx.Err(); err != nil {
		return renderFailure("tool.cancelled", map[string]any{"Tool": "write", "Err": err})
	}
	path := t.ws.resolve(args.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return pathFailure(err, "directory", filepath.Dir(args.Path))
	}
	if _, err := regularFile(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return pathFailure(err, "file", args.Path)
	}
	if err := atomicfile.WriteFile(path, []byte(args.Content)); err != nil {
		return pathFailure(err, "file", args.Path)
	}
	lines := plural(lineCount(args.Content), "line", "lines")
	return Result{Text: render("tool.write.wrote", map[string]any{"Path": args.Path, "Lines": lines}), Summary: lines}
}
