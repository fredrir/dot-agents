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
		return "", Errorf(CodeInvalidAgentName,
			"agent name %q is invalid; use 1-32 lower-case letters, digits, or hyphens starting with a letter, other than %q",
			requested, RootName)
	}
	if taken[requested] {
		return "", Errorf(CodeDuplicateAgentName,
			"agent name %q is already used by another subagent you created; choose another name", requested)
	}
	return requested, nil
}

func IsAncestorPath(ancestor, descendant string) bool {
	if ancestor == descendant {
		return false
	}
	return ancestor == "" || strings.HasPrefix(descendant, ancestor+"/")
}
