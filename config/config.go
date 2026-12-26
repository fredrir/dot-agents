// Package config reads dot-agents.json. Its rules and defaults are all in schema.json.
package config

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/google/jsonschema-go/jsonschema"
)

//go:embed schema.json
var schemaJSON []byte

type Config struct {
	Concurrency int     `json:"concurrency"`
	Model       string  `json:"model"`
	Thinking    string  `json:"thinking"`
	MaxDepth    int     `json:"maxDepth"`
	IdleMinutes float64 `json:"idleMinutes"`
	AnswerLimit int     `json:"answerLimit"`
}

// Load reads the file at path. A missing file means all defaults.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		raw = []byte("{}")
	} else if err != nil {
		return Config{}, err
	}
	config, err := parse(raw)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return config, nil
}

func parse(raw []byte) (Config, error) {
	var schema jsonschema.Schema
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		return Config{}, err
	}
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	if err != nil {
		return Config{}, err
	}
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return Config{}, err
	}
	if err := resolved.Validate(values); err != nil {
		return Config{}, err
	}
	if err := resolved.ApplyDefaults(&values); err != nil {
		return Config{}, err
	}
	merged, err := json.Marshal(values)
	if err != nil {
		return Config{}, err
	}
	var config Config
	return config, json.Unmarshal(merged, &config)
}
