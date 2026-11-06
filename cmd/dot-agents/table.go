package main

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
)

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
