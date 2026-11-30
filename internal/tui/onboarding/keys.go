package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const keyCommandTimeout = 30 * time.Second

const (
	sourceConfig = "config"
	sourceEnv    = "env"
	sourcePi     = "pi"
	sourceLocal  = "local"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type piCredential struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

func readPiAuth(path string) map[string]piCredential {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var auth map[string]piCredential
	if json.Unmarshal(raw, &auth) != nil {
		return nil
	}
	return auth
}

func detectKey(id string, env []string, auth map[string]piCredential) (spec, source string) {
	for _, name := range env {
		if envName.MatchString(name) && strings.TrimSpace(os.Getenv(name)) != "" {
			return "$" + name, sourceEnv
		}
	}
	credential, ok := auth[id]
	key := strings.TrimSpace(credential.Key)
	if !ok || credential.Type != "api_key" || key == "" {
		return "", ""
	}
	switch {
	case strings.HasPrefix(key, "!"):
		return key, sourcePi
	case envName.MatchString(key) && strings.TrimSpace(os.Getenv(key)) != "":
		return "$" + key, sourcePi
	default:
		return key, sourcePi
	}
}

func resolveKey(ctx context.Context, spec string) (string, error) {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "":
		return "", nil
	case strings.HasPrefix(spec, "$"):
		name := strings.Trim(strings.TrimPrefix(spec, "$"), "{}")
		if name == "" {
			return "", errors.New("env var name is empty")
		}
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			return "", fmt.Errorf("%s is empty", name)
		}
		return value, nil
	case strings.HasPrefix(spec, "!"):
		command := strings.TrimSpace(spec[1:])
		if command == "" {
			return "", errors.New("key command is empty")
		}
		ctx, cancel := context.WithTimeout(ctx, keyCommandTimeout)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/bin/sh", "-c", command).Output()
		if err != nil {
			return "", fmt.Errorf("key command failed: %w", err)
		}
		key := strings.TrimSpace(string(out))
		if key == "" {
			return "", errors.New("key command printed nothing")
		}
		return key, nil
	default:
		return spec, nil
	}
}

func maskKey(spec string) string {
	switch {
	case spec == "":
		return ""
	case strings.HasPrefix(spec, "$"), strings.HasPrefix(spec, "!"):
		return spec
	default:
		return "••••••••"
	}
}
