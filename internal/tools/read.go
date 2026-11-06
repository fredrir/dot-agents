package tools

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	defaultReadLimit = 2000
	binarySniffBytes = 8000
)

type read struct{ ws Workspace }

type readArgs struct {
	Path   string `json:"path" jsonschema:"File path, absolute or relative to the working directory"`
	Offset int    `json:"offset,omitempty" jsonschema:"1-based line number to start from"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum number of lines to return, default 2000"`
}

func (read) Spec() llm.ToolSpec {
	return spec[readArgs]("read", "Read a text file. Lines are numbered like cat -n. "+
		"Returns up to 2000 lines starting at offset; use offset and limit to page through larger files. "+
		"Lines longer than 2000 characters are truncated. Directories and binary files are rejected.")
}

func (read) Label(raw json.RawMessage) string {
	return label(raw, func(args readArgs) string { return args.Path })
}

func (t read) Run(_ context.Context, raw json.RawMessage) Result {
	args, err := decode[readArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	if args.Path == "" {
		return Failure("path required")
	}
	if args.Offset < 0 || args.Limit < 0 {
		return Failure("offset and limit must not be negative")
	}
	file, err := os.Open(t.ws.resolve(args.Path))
	if err != nil {
		return pathFailure(err, "file", args.Path)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return pathFailure(err, "file", args.Path)
	}
	if info.IsDir() {
		return Failure("is a directory: %s", args.Path)
	}
	reader := bufio.NewReader(file)
	if head, _ := reader.Peek(binarySniffBytes); isBinary(head) {
		return Failure("binary file: %s", args.Path)
	}
	return t.numbered(reader, args.Path, max(args.Offset, 1), cmp.Or(args.Limit, defaultReadLimit))
}

func (t read) numbered(reader *bufio.Reader, path string, offset, limit int) Result {
	var out strings.Builder
	total, shown := 0, 0
	for shown < limit {
		line, err := reader.ReadString('\n')
		if line != "" {
			total++
			if total >= offset {
				fmt.Fprintf(&out, "%6d\t%s\n", total, truncateLine(strings.TrimRight(line, "\r\n")))
				shown++
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return pathFailure(err, "file", path)
		}
	}
	rest, err := countLines(reader)
	if err != nil {
		return pathFailure(err, "file", path)
	}
	total += rest
	switch {
	case total == 0:
		return Result{Text: "empty file", Summary: plural(0, "line", "lines")}
	case shown == 0:
		return Failure("offset %d past end of file (%s)", offset, plural(total, "line", "lines"))
	}
	text := t.ws.capOutput("read", strings.TrimSuffix(out.String(), "\n"))
	if shown < total {
		text += fmt.Sprintf("\n\n[lines %d-%d of %d]", offset, offset+shown-1, total)
	}
	return Result{Text: text, Summary: plural(shown, "line", "lines")}
}

func countLines(reader io.Reader) (int, error) {
	buf := make([]byte, 64*1024)
	count, last := 0, byte('\n')
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			count += bytes.Count(buf[:n], []byte{'\n'})
			last = buf[n-1]
		}
		if errors.Is(err, io.EOF) {
			if last != '\n' {
				count++
			}
			return count, nil
		}
		if err != nil {
			return count, err
		}
	}
}
