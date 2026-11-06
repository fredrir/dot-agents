package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

const (
	maxConcurrency = 64
	maxDepthLimit  = 8
)

var thinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

var retiredKeys = map[string]string{
	"agentScope":     "roles were removed",
	"agentOverrides": "roles were removed",
}

type Settings struct {
	Concurrency       int      `json:"concurrency"`
	MaxDepth          int      `json:"maxDepth"`
	MaxTasks          int      `json:"maxTasks"`
	IdleTimeoutMin    int      `json:"idleTimeoutMinutes"`
	PiBinary          string   `json:"piBinary"`
	KernelBinary      string   `json:"kernelBinary"`
	DefaultModel      string   `json:"defaultModel"`
	DefaultThinking   string   `json:"defaultThinking"`
	DefaultExtensions []string `json:"defaultExtensions"`
	HasExtensions     bool     `json:"-"`
}

func Defaults() Settings {
	return Settings{Concurrency: 8, MaxDepth: 1, MaxTasks: 256, IdleTimeoutMin: 30}
}

func Parse(raw []byte) (Settings, []string) {
	settings := Defaults()
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return settings, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return settings, []string{fmt.Sprintf("subagents: %v", err)}
	}
	var warnings []string
	decoders := map[string]func(json.RawMessage) error{
		"concurrency":        intField(&settings.Concurrency, 1, maxConcurrency),
		"maxDepth":           intField(&settings.MaxDepth, 0, maxDepthLimit),
		"maxTasks":           intField(&settings.MaxTasks, 1, 4096),
		"idleTimeoutMinutes": intField(&settings.IdleTimeoutMin, 1, 24*60),
		"piBinary":           stringField(&settings.PiBinary),
		"kernelBinary":       stringField(&settings.KernelBinary),
		"defaultModel":       stringField(&settings.DefaultModel),
		"defaultThinking":    thinkingField(&settings.DefaultThinking),
		"defaultExtensions":  extensionsField(&settings),
	}
	for _, key := range sortedKeys(fields) {
		decode, ok := decoders[key]
		switch {
		case ok:
			if err := decode(fields[key]); err != nil {
				warnings = append(warnings, fmt.Sprintf("subagents/%s %v", key, err))
			}
		case retiredKeys[key] != "":
			warnings = append(warnings, fmt.Sprintf("subagents/%s ignored: %s", key, retiredKeys[key]))
		default:
			warnings = append(warnings, fmt.Sprintf("subagents/%s unknown", key))
		}
	}
	return settings, warnings
}

func sortedKeys(fields map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func intField(into *int, minimum, maximum int) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var value int
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("must be an integer")
		}
		if value < minimum || value > maximum {
			return fmt.Errorf("must be from %d through %d", minimum, maximum)
		}
		*into = value
		return nil
	}
}

func stringField(into *string) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		if isNull(raw) {
			return nil
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("must be a string")
		}
		*into = strings.TrimSpace(value)
		return nil
	}
}

func thinkingField(into *string) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil || !slices.Contains(thinkingLevels, value) {
			return fmt.Errorf("must be one of %s", strings.Join(thinkingLevels, ", "))
		}
		*into = value
		return nil
	}
}

func extensionsField(settings *Settings) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var values []string
		if err := json.Unmarshal(raw, &values); err != nil {
			return fmt.Errorf("must be an array of strings")
		}
		settings.DefaultExtensions = slices.DeleteFunc(values, func(value string) bool {
			return strings.TrimSpace(value) == ""
		})
		settings.HasExtensions = true
		return nil
	}
}
