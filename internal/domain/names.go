package domain

import (
	"fmt"
	"regexp"
	"strings"
)

const RootName = "lead"

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func ValidChildName(name string) bool {
	return namePattern.MatchString(name) && name != RootName
}

func JoinPath(parentPath, name string) string {
	if parentPath == "" {
		return name
	}
	return parentPath + "/" + name
}

func Address(path string) string {
	if path == "" {
		return RootName
	}
	return path
}

func PathOf(address string) string {
	address = strings.TrimSpace(address)
	if address == RootName {
		return ""
	}
	return address
}

func ChooseChildName(requested string, taken map[string]bool) (string, error) {
	if requested == "" {
		for ordinal := 1; ; ordinal++ {
			candidate := fmt.Sprintf("agent-%d", ordinal)
			if !taken[candidate] {
				return candidate, nil
			}
		}
	}
	if !ValidChildName(requested) {
		return "", ErrorfKey(CodeInvalidAgentName, "error.agent.name_invalid", map[string]any{
			"Requested": requested,
			"Root":      RootName,
		})
	}
	if taken[requested] {
		return "", ErrorfKey(CodeDuplicateAgentName, "error.agent.name_duplicate", map[string]any{
			"Requested": requested,
		})
	}
	return requested, nil
}

func IsAncestorPath(ancestor, descendant string) bool {
	if ancestor == descendant {
		return false
	}
	return ancestor == "" || strings.HasPrefix(descendant, ancestor+"/")
}
