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
	Path    string `json:"path" jsonschema:"File path, absolute or relative to the working directory"`
	Content string `json:"content" jsonschema:"Full file content"`
}

func (write) Spec() llm.ToolSpec {
	return spec[writeArgs]("write", "Write content to a file, replacing it if it exists. "+
		"Missing parent directories are created. Prefer edit for changes to existing files.")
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
		return Failure("path required")
	}
	if err := ctx.Err(); err != nil {
		return Failure("write cancelled: %v", err)
	}
	path := t.ws.resolve(args.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return pathFailure(err, "directory", filepath.Dir(args.Path))
	}
	// A missing path is a new file, but an existing path must be regular.
	// Devices and FIFOs would otherwise be handed to atomicfile, which only
	// reports a generic error after creating the temporary file.
	if _, err := regularFile(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return pathFailure(err, "file", args.Path)
	}
	if err := atomicfile.WriteFile(path, []byte(args.Content)); err != nil {
		return pathFailure(err, "file", args.Path)
	}
	lines := plural(lineCount(args.Content), "line", "lines")
	return Result{Text: "wrote " + args.Path + " (" + lines + ")", Summary: lines}
}
