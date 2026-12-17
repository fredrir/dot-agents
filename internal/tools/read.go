package tools

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	defaultReadLimit = 2000
	binarySniffBytes = 8000
	maxReadLineBytes = 1 << 20
	maxReadBytes     = 16 << 20
	readBufferSize   = 64 << 10
	readCtxInterval  = 256
)

var errReadLimit = errors.New("read byte limit reached")

type read struct{ ws Workspace }

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

func (read) Spec() llm.ToolSpec {
	return spec[readArgs]("read")
}

func (read) Label(raw json.RawMessage) string {
	return label(raw, func(args readArgs) string { return args.Path })
}

func (t read) Run(ctx context.Context, raw json.RawMessage) Result {
	args, err := decode[readArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	if args.Path == "" {
		return renderFailure("tool.arg.path_required", nil)
	}
	if args.Offset < 0 || args.Limit < 0 {
		return renderFailure("tool.read.negative_offset", nil)
	}
	if err := ctx.Err(); err != nil {
		return renderFailure("tool.cancelled", map[string]any{"Tool": "read", "Err": err})
	}
	path := t.ws.resolve(args.Path)
	if _, err := regularFile(path); err != nil {
		return pathFailure(err, "file", args.Path)
	}
	file, _, err := openRegular(path)
	if err != nil {
		return pathFailure(err, "file", args.Path)
	}
	defer func() { _ = file.Close() }()
	reader := bufio.NewReaderSize(file, readBufferSize)
	if head, _ := reader.Peek(binarySniffBytes); isBinary(head) {
		return renderFailure("tool.read.binary_file", map[string]any{"Path": args.Path})
	}
	return t.numbered(ctx, reader, args.Path, max(args.Offset, 1), cmp.Or(args.Limit, defaultReadLimit))
}

func (t read) numbered(ctx context.Context, reader *bufio.Reader, path string, offset, limit int) Result {
	var out strings.Builder
	total, shown := 0, 0
	lines := &lineReader{ctx: ctx, reader: reader, remaining: maxReadBytes + 1}
	capped := false
	for shown < limit {
		if err := ctx.Err(); err != nil {
			return renderFailure("tool.cancelled", map[string]any{"Tool": "read", "Err": err})
		}
		line, consumed, err := lines.next(maxReadLineBytes)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && !errors.Is(err, errReadLimit) {
			return readFailure(ctx, err, path)
		}
		if consumed > 0 {
			total++
			if total >= offset {
				fmt.Fprintf(&out, "%6d\t%s\n", total, truncateLine(strings.TrimRight(string(line), "\r\n")))
				shown++
			}
		}
		if errors.Is(err, errReadLimit) {
			capped = true
			break
		}
	}
	if !capped {
		counted := 0
		for {
			if counted%readCtxInterval == 0 {
				if err := ctx.Err(); err != nil {
					return renderFailure("tool.cancelled", map[string]any{"Tool": "read", "Err": err})
				}
			}
			_, consumed, err := lines.next(0)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil && !errors.Is(err, errReadLimit) {
				return readFailure(ctx, err, path)
			}
			if consumed > 0 {
				total++
				counted++
			}
			if errors.Is(err, errReadLimit) {
				capped = true
				break
			}
		}
	}
	switch {
	case total == 0:
		return Result{Text: text("tool.read.empty_file"), Summary: plural(0, "line", "lines")}
	case shown == 0 && capped:
		return renderFailure("tool.read.offset_not_reached", map[string]any{"Offset": offset, "MiB": maxReadBytes >> 20})
	case shown == 0:
		return renderFailure("tool.read.offset_past_eof", map[string]any{"Offset": offset, "Lines": plural(total, "line", "lines")})
	}
	body := t.ws.capOutputAt("read", strings.TrimSuffix(out.String(), "\n"), defaultModelMaxBytes, defaultReadLimit)
	if capped {
		body += "\n\n" + render("tool.read.limit_stopped", map[string]any{
			"Start": offset, "End": offset + shown - 1, "MiB": maxReadBytes >> 20,
		})
	} else if shown < total {
		body += "\n\n" + render("tool.read.lines_range", map[string]any{
			"Start": offset, "End": offset + shown - 1, "Total": total,
		})
	}
	return Result{Text: body, Summary: plural(shown, "line", "lines")}
}

func readFailure(ctx context.Context, err error, path string) Result {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return renderFailure("tool.cancelled", map[string]any{"Tool": "read", "Err": ctxErr})
	}
	return pathFailure(err, "file", path)
}

type lineReader struct {
	ctx       context.Context
	reader    *bufio.Reader
	remaining int
}

func (l *lineReader) next(max int) (line []byte, consumed int, err error) {
	for {
		if err := l.ctx.Err(); err != nil {
			return line, consumed, err
		}
		if l.remaining <= 0 {
			if _, err := l.reader.Peek(1); errors.Is(err, io.EOF) {
				return nil, 0, io.EOF
			}
			return line, consumed, errReadLimit
		}
		chunk, readErr := l.reader.ReadSlice('\n')
		n := min(len(chunk), l.remaining)
		if n > 0 {
			if room := max - len(line); room > 0 {
				line = append(line, chunk[:min(n, room)]...)
			}
			consumed += n
			l.remaining -= n
		}
		if n < len(chunk) {
			return line, consumed, errReadLimit
		}
		switch {
		case readErr == nil:
			return line, consumed, nil
		case errors.Is(readErr, bufio.ErrBufferFull):
			continue
		case errors.Is(readErr, io.EOF):
			if consumed == 0 {
				return nil, 0, io.EOF
			}
			return line, consumed, nil
		default:
			return line, consumed, readErr
		}
	}
}
