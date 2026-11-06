package tools

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fredrir/dot-agents/internal/llm"
)

const maxListEntries = 500

type list struct{ ws Workspace }

type listArgs struct {
	Path string `json:"path,omitempty" jsonschema:"Directory to list, default the working directory"`
}

func (list) Spec() llm.ToolSpec {
	return spec[listArgs]("ls", "List the entries of one directory, sorted by name, with directories marked by a trailing slash. "+
		"Not recursive; use glob to find files in subdirectories.")
}

func (list) Label(raw json.RawMessage) string {
	return label(raw, func(args listArgs) string { return displayPath(args.Path) })
}

func (t list) Run(_ context.Context, raw json.RawMessage) Result {
	args, err := decode[listArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	dir := t.ws.resolve(args.Path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return pathFailure(err, "directory", displayPath(args.Path))
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		name := entry.Name()
		if isDir(dir, entry) {
			name += "/"
		}
		names = append(names, name)
	}
	return capped(names, maxListEntries, "empty directory", "entry", "entries")
}

func isDir(dir string, entry fs.DirEntry) bool {
	if entry.Type()&fs.ModeSymlink == 0 {
		return entry.IsDir()
	}
	info, err := os.Stat(filepath.Join(dir, entry.Name()))
	return err == nil && info.IsDir()
}
