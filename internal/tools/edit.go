package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aymanbagabas/go-udiff"

	"github.com/fredrir/dot-agents/internal/atomicfile"
	"github.com/fredrir/dot-agents/internal/llm"
)

// maxEditFileBytes bounds the whole-file read and diff. Larger files are
// rejected instead of risking an out-of-memory failure.
const maxEditFileBytes = 16 << 20

type edit struct{ ws Workspace }

type editArgs struct {
	Path       string `json:"path" jsonschema:"File path, absolute or relative to the working directory"`
	OldString  string `json:"old_string" jsonschema:"Exact text to replace, including whitespace and indentation"`
	NewString  string `json:"new_string" jsonschema:"Replacement text"`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"Replace every occurrence instead of requiring a unique match"`
}

func (edit) Spec() llm.ToolSpec {
	return spec[editArgs]("edit", "Replace exact text in a file. old_string must match the file byte for byte "+
		"and occur exactly once unless replace_all is set; include surrounding lines to make it unique. "+
		"Returns a diff of the change.")
}

func (edit) Label(raw json.RawMessage) string {
	return label(raw, func(args editArgs) string { return args.Path })
}

func (t edit) Run(ctx context.Context, raw json.RawMessage) Result {
	args, err := decode[editArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	switch {
	case args.Path == "":
		return Failure("path required")
	case args.OldString == "":
		return Failure("old_string required")
	case args.OldString == args.NewString:
		return Failure("old_string and new_string are identical")
	}
	if err := ctx.Err(); err != nil {
		return Failure("edit cancelled: %v", err)
	}
	path := t.ws.resolve(args.Path)
	data, err := readRegularFile(path, maxEditFileBytes)
	if err != nil {
		return pathFailure(err, "file", args.Path)
	}
	if err := ctx.Err(); err != nil {
		return Failure("edit cancelled: %v", err)
	}
	before := string(data)
	count := strings.Count(before, args.OldString)
	switch {
	case count == 0:
		return Failure("old_string not found in %s", args.Path)
	case count > 1 && !args.ReplaceAll:
		return Failure("old_string matches %d times in %s", count, args.Path)
	}
	after := strings.Replace(before, args.OldString, args.NewString, count)
	if err := atomicfile.WriteFile(path, []byte(after)); err != nil {
		return pathFailure(err, "file", args.Path)
	}
	header := "edited " + args.Path
	if count > 1 {
		header += fmt.Sprintf(" (%d replacements)", count)
	}
	body, summary := diff(args.Path, before, after)
	return Result{Text: header + "\n\n" + body, Summary: summary}
}

func diff(name, before, after string) (string, string) {
	unified, err := udiff.ToUnifiedDiff(name, name, before, udiff.Lines(before, after), udiff.DefaultContextLines)
	if err != nil {
		return "", ""
	}
	kinds := map[udiff.OpKind]int{}
	for _, hunk := range unified.Hunks {
		for _, line := range hunk.Lines {
			kinds[line.Kind]++
		}
	}
	text := unified.String()
	for range 2 {
		_, text, _ = strings.Cut(text, "\n")
	}
	return strings.TrimSuffix(text, "\n"), fmt.Sprintf("+%d -%d", kinds[udiff.Insert], kinds[udiff.Delete])
}
