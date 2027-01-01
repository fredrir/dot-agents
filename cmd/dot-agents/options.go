package main

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
)

const (
	programName = "dot-agents"
	piCommand   = "pi"
	modeMCP     = "mcp"
	modeChannel = "channel"
)

type commandMode struct {
	name        string
	description string
}

var modes = []commandMode{
	{name: modeMCP, description: "run as an MCP server"},
	{name: modeChannel, description: "run as an MCP channel server"},
}

func isMode(name string) bool {
	for _, mode := range modes {
		if mode.name == name {
			return true
		}
	}
	return false
}

func modeNames() []string {
	names := make([]string, len(modes))
	for index, mode := range modes {
		names[index] = mode.name
	}
	return names
}

type optionKind int

const (
	booleanOption optionKind = iota
	fileOption
	directoryOption
	choiceOption
)

type optionSpec struct {
	name         string
	short        string
	placeholder  string
	usage        string
	kind         optionKind
	choices      []string
	defaultValue string
	stringValue  *string
	boolValue    *bool
}

type options struct {
	config      string
	sessionDir  string
	status      bool
	completions string
	help        bool
	version     bool
}

func bindOptions(home string) (*options, []optionSpec) {
	values := &options{}
	specs := []optionSpec{
		{
			name:      "status",
			short:     "s",
			usage:     "show running agents",
			kind:      booleanOption,
			boolValue: &values.status,
		},
		{
			name:        "completions",
			placeholder: "SHELL",
			usage:       "print shell completions",
			kind:        choiceOption,
			choices:     completionShellNames(),
			stringValue: &values.completions,
		},
		{
			name:         "config",
			placeholder:  "FILE",
			usage:        "settings",
			kind:         fileOption,
			defaultValue: filepath.Join(home, "dot-agents.json"),
			stringValue:  &values.config,
		},
		{
			name:         "session-dir",
			placeholder:  "DIR",
			usage:        "directory for the workers of all projects",
			kind:         directoryOption,
			defaultValue: filepath.Join(home, "dot-agents"),
			stringValue:  &values.sessionDir,
		},
		{
			name:      "version",
			short:     "v",
			usage:     "show version",
			kind:      booleanOption,
			boolValue: &values.version,
		},
		{
			name:      "help",
			short:     "h",
			usage:     "show help",
			kind:      booleanOption,
			boolValue: &values.help,
		},
	}
	for _, spec := range specs {
		bindFlag(spec, spec.name)
		if spec.short != "" {
			bindFlag(spec, spec.short)
		}
	}
	return values, specs
}

func bindFlag(spec optionSpec, name string) {
	if spec.kind == booleanOption {
		flag.BoolVar(spec.boolValue, name, false, spec.usage)
		return
	}
	flag.StringVar(spec.stringValue, name, spec.defaultValue, spec.usage)
}

func usage(writer io.Writer, specs []optionSpec) {
	parts := []string{programName}
	if names := modeNames(); len(names) > 0 {
		parts = append(parts, "["+strings.Join(names, " | ")+"]")
	}
	for _, spec := range specs {
		parts = append(parts, "["+optionLabel(spec, " | ")+"]")
	}
	parts = append(parts, "[-- "+strings.ToUpper(piCommand)+" [ARG...]]")
	_, _ = fmt.Fprintln(writer, "usage: "+strings.Join(parts, " "))
	_, _ = fmt.Fprintln(writer)

	display := slices.Clone(specs)
	slices.SortFunc(display, func(left, right optionSpec) int {
		return strings.Compare(left.name, right.name)
	})
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	for _, spec := range display {
		_, _ = fmt.Fprintf(table, "  %s\t%s\n", optionLabel(spec, ", "), optionDescription(spec))
	}
	_ = table.Flush()
}

func optionLabel(spec optionSpec, separator string) string {
	label := "--" + spec.name
	if spec.short != "" {
		label += separator + "-" + spec.short
	}
	if spec.placeholder != "" {
		label += " " + spec.placeholder
	}
	return label
}

func optionDescription(spec optionSpec) string {
	description := spec.usage
	if spec.placeholder != "" && spec.defaultValue != "" {
		description += fmt.Sprintf(" (default %q)", spec.defaultValue)
	}
	return description
}
