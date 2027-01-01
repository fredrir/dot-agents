package main

import (
	"fmt"
	"io"
	"strings"
)

type completionShell struct {
	name   string
	render func([]optionSpec) string
}

var completionShells = []completionShell{
	{name: "bash", render: renderBashCompletions},
	{name: "fish", render: renderFishCompletions},
	{name: "zsh", render: renderZshCompletions},
}

func completionShellNames() []string {
	names := make([]string, len(completionShells))
	for index, shell := range completionShells {
		names[index] = shell.name
	}
	return names
}

func printCompletions(writer io.Writer, shell string, specs []optionSpec) error {
	for _, candidate := range completionShells {
		if candidate.name == shell {
			_, err := io.WriteString(writer, candidate.render(specs))
			return err
		}
	}
	return fmt.Errorf("unsupported shell %q: want %s", shell, formatChoices(completionShellNames()))
}

func formatChoices(choices []string) string {
	if len(choices) == 0 {
		return ""
	}
	if len(choices) == 1 {
		return choices[0]
	}
	return strings.Join(choices[:len(choices)-1], ", ") + " or " + choices[len(choices)-1]
}

func shellIdentifier(name string) string {
	return strings.ReplaceAll(name, "-", "_")
}

func singleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func fishQuote(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

func optionAliases(spec optionSpec) []string {
	aliases := []string{"--" + spec.name}
	if spec.short != "" {
		aliases = append(aliases, "-"+spec.short)
	}
	return aliases
}

func renderBashCompletions(specs []optionSpec) string {
	function := "_" + shellIdentifier(programName)
	flags := make([]string, 0, len(specs)*2)
	valueOptions := make([]string, 0, len(specs)*2)
	for _, spec := range specs {
		flags = append(flags, optionAliases(spec)...)
		if spec.kind != booleanOption {
			valueOptions = append(valueOptions, optionAliases(spec)...)
		}
	}

	var script strings.Builder
	fmt.Fprintf(&script, "%s() {\n", function)
	script.WriteString("  local cur prev i word\n")
	script.WriteString("  COMPREPLY=()\n")
	script.WriteString("  cur=\"${COMP_WORDS[COMP_CWORD]}\"\n")
	script.WriteString("  prev=\"${COMP_WORDS[COMP_CWORD-1]}\"\n\n")
	script.WriteString("  case \"$prev\" in\n")
	for _, spec := range specs {
		action := bashValueAction(spec)
		if action == "" {
			continue
		}
		fmt.Fprintf(&script, "    %s)\n", strings.Join(optionAliases(spec), "|"))
		fmt.Fprintf(&script, "      COMPREPLY=($(compgen %s -- \"$cur\"))\n", action)
		script.WriteString("      return\n")
		script.WriteString("      ;;\n")
	}
	script.WriteString("  esac\n\n")
	script.WriteString("  if (( COMP_CWORD == 1 )) && [[ \"$cur\" != -* ]]; then\n")
	fmt.Fprintf(&script, "    COMPREPLY=($(compgen -W %q -- \"$cur\"))\n", strings.Join(modeNames(), " "))
	script.WriteString("    return\n")
	script.WriteString("  fi\n\n")
	script.WriteString("  for ((i = 1; i < COMP_CWORD; i++)); do\n")
	script.WriteString("    word=\"${COMP_WORDS[i]}\"\n")
	script.WriteString("    if [[ \"$word\" == \"--\" ]]; then\n")
	script.WriteString("      COMPREPLY=($(compgen -f -- \"$cur\"))\n")
	script.WriteString("      return\n")
	script.WriteString("    fi\n")
	if len(valueOptions) > 0 {
		script.WriteString("    case \"$word\" in\n")
		fmt.Fprintf(&script, "      %s)\n", strings.Join(valueOptions, "|"))
		script.WriteString("        ((i++))\n")
		script.WriteString("        ;;\n")
		script.WriteString("    esac\n")
	}
	script.WriteString("  done\n\n")
	script.WriteString("  if [[ \"$cur\" == -* ]]; then\n")
	fmt.Fprintf(&script, "    COMPREPLY=($(compgen -W %q -- \"$cur\"))\n", strings.Join(flags, " "))
	script.WriteString("  else\n")
	script.WriteString("    COMPREPLY=($(compgen -f -- \"$cur\"))\n")
	script.WriteString("  fi\n")
	script.WriteString("}\n")
	fmt.Fprintf(&script, "complete -F %s %s\n", function, programName)
	return script.String()
}

func bashValueAction(spec optionSpec) string {
	switch spec.kind {
	case fileOption:
		return "-f"
	case directoryOption:
		return "-d"
	case choiceOption:
		return fmt.Sprintf("-W %q", strings.Join(spec.choices, " "))
	default:
		return ""
	}
}

func renderFishCompletions(specs []optionSpec) string {
	firstArgument := "__" + shellIdentifier(programName) + "_first_argument"
	var script strings.Builder
	fmt.Fprintf(&script, "function %s\n", firstArgument)
	script.WriteString("    set -l tokens (commandline -opc)\n")
	script.WriteString("    test (count $tokens) -eq 1\n")
	script.WriteString("end\n\n")
	for _, mode := range modes {
		fmt.Fprintf(&script, "complete -c %s -n %s -a %s -d %s\n",
			programName, fishQuote(firstArgument), fishQuote(mode.name), fishQuote(mode.description))
	}
	for _, spec := range specs {
		parts := []string{"complete -c " + programName}
		if spec.short != "" {
			parts = append(parts, "-s "+spec.short)
		}
		parts = append(parts, "-l "+spec.name)
		switch spec.kind {
		case booleanOption:
		case fileOption:
			parts = append(parts, "-r -F")
		case directoryOption:
			parts = append(parts, "-r -a '(__fish_complete_directories)'")
		case choiceOption:
			parts = append(parts, "-x -a "+fishQuote(strings.Join(spec.choices, " ")))
		}
		parts = append(parts, "-d "+fishQuote(spec.usage))
		fmt.Fprintf(&script, "%s\n", strings.Join(parts, " "))
	}
	return script.String()
}

func renderZshCompletions(specs []optionSpec) string {
	function := "_" + programName
	var script strings.Builder
	fmt.Fprintf(&script, "#compdef %s\n\n", programName)
	fmt.Fprintf(&script, "%s() {\n", function)
	script.WriteString("  local curcontext=\"$curcontext\"\n")
	script.WriteString("  typeset -A opt_args\n\n")
	script.WriteString("  local -a flags=(\n")
	for _, spec := range specs {
		for _, option := range zshOptionSpecs(spec) {
			fmt.Fprintf(&script, "    %s\n", singleQuote(option))
		}
	}
	script.WriteString("  )\n\n")
	script.WriteString("  if (( CURRENT == 2 )) && [[ $PREFIX != -* ]]; then\n")
	script.WriteString("    _alternative \\\n")
	fmt.Fprintf(&script, "      %s \\\n", singleQuote("modes:mode:("+strings.Join(modeNames(), " ")+")"))
	script.WriteString("      'files:argument:_files'\n")
	script.WriteString("    return\n")
	script.WriteString("  fi\n\n")
	script.WriteString("  local -i i\n")
	script.WriteString("  for (( i = 2; i < CURRENT; i++ )); do\n")
	script.WriteString("    if [[ $words[i] == -- ]]; then\n")
	script.WriteString("      _files\n")
	script.WriteString("      return\n")
	script.WriteString("    fi\n")
	script.WriteString("  done\n\n")
	script.WriteString("  _arguments -C \\\n")
	script.WriteString("    $flags \\\n")
	script.WriteString("    '*:argument:_files'\n")
	script.WriteString("}\n\n")
	fmt.Fprintf(&script, "%s \"$@\"\n", function)
	return script.String()
}

func zshOptionSpecs(spec optionSpec) []string {
	group := ""
	if spec.short != "" {
		group = "(-" + spec.short + " --" + spec.name + ")"
	}
	argument := zshArgument(spec)
	longOption := "--" + spec.name
	if spec.kind != booleanOption {
		longOption += "="
	}
	longSpec := group + longOption + "[" + spec.usage + "]" + argument
	if spec.short == "" {
		return []string{longSpec}
	}
	shortOption := group + "-" + spec.short + "[" + spec.usage + "]" + argument
	return []string{shortOption, longSpec}
}

func zshArgument(spec optionSpec) string {
	switch spec.kind {
	case booleanOption:
		return ""
	case fileOption:
		return ":" + spec.placeholder + ":_files"
	case directoryOption:
		return ":" + spec.placeholder + ":_files -/"
	case choiceOption:
		return ":" + spec.placeholder + ":(" + strings.Join(spec.choices, " ") + ")"
	default:
		return ""
	}
}
