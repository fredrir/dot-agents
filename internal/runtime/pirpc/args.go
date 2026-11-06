package pirpc

import (
	"os"
	"strings"

	"github.com/fredrir/dot-agents/internal/runtime"
)

type Launcher struct {
	Command string
	Args    []string
}

func childArgs(spec runtime.Spec) []string {
	args := []string{"--mode", "rpc", "--session-dir", spec.SessionDir}
	switch {
	case spec.SessionFile != "":
		args = append(args, "--session", spec.SessionFile)
	case spec.ForkFrom != "":
		args = append(args, "--fork", spec.ForkFrom)
		if spec.SessionID != "" {
			args = append(args, "--session-id", spec.SessionID)
		}
	case spec.SessionID != "":
		args = append(args, "--session-id", spec.SessionID)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Thinking != "" {
		args = append(args, "--thinking", spec.Thinking)
	}
	if spec.HasExtensions {
		args = append(args, "--no-extensions")
	}
	if spec.BridgeEntry != "" {
		args = append(args, "-e", spec.BridgeEntry)
	}
	if spec.HasExtensions {
		for _, entry := range spec.Extensions {
			args = append(args, "-e", expandHome(entry))
		}
	}
	return args
}

func expandHome(entry string) string {
	if entry != "~" && !strings.HasPrefix(entry, "~/") {
		return entry
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return entry
	}
	return home + entry[1:]
}
