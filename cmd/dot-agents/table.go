package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/fredrir/dot-agents/internal/textsafe"
)

func cell(s string) string { return textsafe.OneLine(s) }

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
