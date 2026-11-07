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
	// maxReadLineBytes bounds one line's allocation. Longer lines are cut for
	// output and the rest is drained without being retained.
	maxReadLineBytes = 1 << 20
	// maxReadBytes bounds how much of a file a single read scans. Without it a
	// huge file would be read to count lines for the "of N" footer.
	maxReadBytes   = 16 << 20
	readBufferSize = 64 << 10
	// readCtxInterval is how many lines may be counted between context checks.
	readCtxInterval = 256
)

// errReadLimit reports that the scan budget was exhausted mid-file.
var errReadLimit = errors.New("read byte limit reached")

type read struct{ ws Workspace }

type readArgs struct {
	Path   string `json:"path" jsonschema:"File path, absolute or relative to the working directory"`
	Offset int    `json:"offset,omitempty" jsonschema:"1-based line number to start from"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum number of lines to return, default 2000"`
}

func (read) Spec() llm.ToolSpec {
	return spec[readArgs]("read", "Read a text file. Lines are numbered like cat -n. "+
		"Returns up to 2000 lines starting at offset; use offset and limit to page through larger files. "+
		"Lines longer than 2000 characters are truncated. Directories, binary files and other "+
		"non-regular files such as devices and FIFOs are rejected.")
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
		return Failure("path required")
	}
	if args.Offset < 0 || args.Limit < 0 {
		return Failure("offset and limit must not be negative")
	}
	if err := ctx.Err(); err != nil {
		return Failure("read cancelled: %v", err)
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
		return Failure("binary file: %s", args.Path)
	}
	return t.numbered(ctx, reader, args.Path, max(args.Offset, 1), cmp.Or(args.Limit, defaultReadLimit))
}

func (t read) numbered(ctx context.Context, reader *bufio.Reader, path string, offset, limit int) Result {
	var out strings.Builder
	total, shown := 0, 0
	// One extra byte distinguishes a file of exactly maxReadBytes from a
	// larger one without scanning beyond the budget.
	lines := &lineReader{ctx: ctx, reader: reader, remaining: maxReadBytes + 1}
	capped := false
	for shown < limit {
		if err := ctx.Err(); err != nil {
			return Failure("read cancelled: %v", err)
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
					return Failure("read cancelled: %v", err)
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
		return Result{Text: "empty file", Summary: plural(0, "line", "lines")}
	case shown == 0 && capped:
		return Failure("offset %d not reached within the %d MiB read limit", offset, maxReadBytes>>20)
	case shown == 0:
		return Failure("offset %d past end of file (%s)", offset, plural(total, "line", "lines"))
	}
	text := t.ws.capOutputAt("read", strings.TrimSuffix(out.String(), "\n"), defaultModelMaxBytes, defaultReadLimit)
	if capped {
		text += fmt.Sprintf("\n\n[lines %d-%d; stopped at the %d MiB read limit; file continues]",
			offset, offset+shown-1, maxReadBytes>>20)
	} else if shown < total {
		text += fmt.Sprintf("\n\n[lines %d-%d of %d]", offset, offset+shown-1, total)
	}
	return Result{Text: text, Summary: plural(shown, "line", "lines")}
}

func readFailure(ctx context.Context, err error, path string) Result {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Failure("read cancelled: %v", ctxErr)
	}
	return pathFailure(err, "file", path)
}

// lineReader reads newline-terminated lines with bounded memory. The scan
// budget is shared across calls so a huge file cannot be read without limit.
type lineReader struct {
	ctx       context.Context
	reader    *bufio.Reader
	remaining int
}

// next returns one line, including its newline, retaining at most max bytes.
// consumed is the number of bytes removed from the stream; the rest of an
// overlong line is drained but not retained. io.EOF means a clean end of file,
// and errReadLimit means the scan budget was reached first.
func (l *lineReader) next(max int) (line []byte, consumed int, err error) {
	for {
		if err := l.ctx.Err(); err != nil {
			return line, consumed, err
		}
		if l.remaining <= 0 {
			// A file that ends exactly on the budget is complete, not capped.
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
