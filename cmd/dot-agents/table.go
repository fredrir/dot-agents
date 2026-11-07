package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/fredrir/dot-agents/internal/textsafe"
)

// cell sanitizes an untrusted value for a single-line table column. Agent
// descriptions, pin bodies, paths and receipt metadata all come from stored
// text that may contain terminal escapes or embedded newlines.
func cell(s string) string { return textsafe.OneLine(s) }

// cells sanitizes a list of untrusted values and joins them for display.
func cells(values []string) string {
	safe := make([]string, len(values))
	for i, value := range values {
		safe[i] = cell(value)
	}
	return strings.Join(safe, ", ")
}

type table struct {
	w   *tabwriter.Writer
	err error
}

func newTable(out io.Writer) *table {
	return &table{w: tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)}
}

func (t *table) line(format string, args ...any) {
	if t.err != nil {
		return
	}
	_, t.err = fmt.Fprintf(t.w, format+"\n", args...)
}

func (t *table) flush() error {
	return errors.Join(t.err, t.w.Flush())
}
