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

const maxEditFileBytes = 16 << 20

type edit struct{ ws Workspace }

type editArgs struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
}

func (edit) Spec() llm.ToolSpec {
	return spec[editArgs]("edit")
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
		return renderFailure("tool.arg.path_required", nil)
	case args.OldString == "":
		return renderFailure("tool.edit.old_string_required", nil)
	case args.OldString == args.NewString:
		return renderFailure("tool.edit.identical", nil)
	}
	if err := ctx.Err(); err != nil {
		return renderFailure("tool.cancelled", map[string]any{"Tool": "edit", "Err": err})
	}
	path := t.ws.resolve(args.Path)
	data, err := readRegularFile(path, maxEditFileBytes)
	if err != nil {
		return pathFailure(err, "file", args.Path)
	}
	if err := ctx.Err(); err != nil {
		return renderFailure("tool.cancelled", map[string]any{"Tool": "edit", "Err": err})
	}
	before := string(data)
	count := strings.Count(before, args.OldString)
	switch {
	case count == 0:
		return renderFailure("tool.edit.not_found", map[string]any{"Path": args.Path})
	case count > 1 && !args.ReplaceAll:
		return renderFailure("tool.edit.multiple_matches", map[string]any{"Count": count, "Path": args.Path})
	}
	after := strings.Replace(before, args.OldString, args.NewString, count)
	if err := atomicfile.WriteFile(path, []byte(after)); err != nil {
		return pathFailure(err, "file", args.Path)
	}
	header := render("tool.edit.edited", map[string]any{"Path": args.Path})
	if count > 1 {
		header = render("tool.edit.edited_with_replacements", map[string]any{"Path": args.Path, "Count": count})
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
