package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	APIResponses   = "openai-responses"
	APICompletions = "openai-completions"

	EnvConfig = "DOT_AGENTS_CONFIG"
)

var apis = []string{APIResponses, APICompletions}

// utf8BOM is the byte order mark some editors (and Windows tools) write at the
// start of a file. JSON does not allow it, so it is stripped before decoding,
// matching the Lua loader. A UTF-16 BOM is left alone: the decode error names
// the file and the offending byte far better than a guessed re-encoding.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

type File struct {
	Model     string              `json:"model"`
	Thinking  string              `json:"thinking,omitempty"`
	Providers map[string]Provider `json:"providers"`
	Subagents json.RawMessage     `json:"subagents,omitempty"`
}

type Provider struct {
	API     string            `json:"api"`
	BaseURL string            `json:"baseUrl"`
	APIKey  string            `json:"apiKey,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Compat  Compat            `json:"compat,omitzero"`
	Models  []Model           `json:"models"`
}

type Compat struct {
	ReasoningContent   bool `json:"reasoningContent,omitempty"`
	EncryptedReasoning bool `json:"encryptedReasoning,omitempty"`
	MaxTokens          bool `json:"maxTokens,omitempty"`
}

type Model struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	ContextWindow int64    `json:"contextWindow,omitempty"`
	MaxTokens     int64    `json:"maxTokens,omitempty"`
	Thinking      []string `json:"thinking,omitempty"`
}

func DefaultPath() (string, error) {
	if path := os.Getenv(EnvConfig); path != "" {
		return path, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "dot-agents", "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "dot-agents", "settings.json"), nil
}

func Load(path string) (File, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("read config: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, utf8BOM)))
	decoder.DisallowUnknownFields()
	var file File
	if err := decoder.Decode(&file); err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	var extra any
	err = decoder.Decode(&extra)
	if err == nil {
		return File{}, fmt.Errorf("%s: %w", path, errors.New("trailing data"))
	}
	if !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := file.Validate(); err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	return file, nil
}

func (f File) Validate() error {
	var problems []error
	if len(f.Providers) == 0 {
		problems = append(problems, errors.New("providers: at least one required"))
	}
	for name, provider := range f.Providers {
		problems = append(problems, provider.validate(name)...)
	}
	if _, _, err := f.Lookup(f.Model); err != nil {
		problems = append(problems, fmt.Errorf("model: %w", err))
	}
	if f.Thinking != "" && !slices.Contains(thinkingLevels, f.Thinking) {
		problems = append(problems, fmt.Errorf("thinking: must be one of %s", strings.Join(thinkingLevels, ", ")))
	}
	return errors.Join(problems...)
}

func (p Provider) validate(name string) []error {
	var problems []error
	fail := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf("providers/"+name+"/"+format, args...))
	}
	if strings.Contains(name, "/") || strings.TrimSpace(name) == "" {
		fail("name must be non-empty without /")
	}
	if !slices.Contains(apis, p.API) {
		fail("api: must be one of %s", strings.Join(apis, ", "))
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		fail("baseUrl: required")
	}
	if len(p.Models) == 0 {
		fail("models: at least one required")
	}
	seen := map[string]bool{}
	for i, model := range p.Models {
		switch {
		case strings.TrimSpace(model.ID) == "":
			fail("models/%d/id: required", i)
		case seen[model.ID]:
			fail("models/%d/id: duplicate %s", i, model.ID)
		}
		seen[model.ID] = true
		for _, level := range model.Thinking {
			if level == "off" || !slices.Contains(thinkingLevels, level) {
				fail("models/%d/thinking: unknown level %s", i, level)
			}
		}
	}
	return problems
}

// Lookup resolves a "provider/model" reference; model ids may contain slashes.
func (f File) Lookup(ref string) (Provider, Model, error) {
	name, id, ok := strings.Cut(ref, "/")
	if !ok || id == "" {
		return Provider{}, Model{}, fmt.Errorf("want provider/model, got %q", ref)
	}
	provider, ok := f.Providers[name]
	if !ok {
		return Provider{}, Model{}, fmt.Errorf("unknown provider %s", name)
	}
	for _, model := range provider.Models {
		if model.ID == id {
			return provider, model, nil
		}
	}
	return Provider{}, Model{}, fmt.Errorf("unknown model %s", ref)
}

func (f File) Refs() []string {
	var refs []string
	for _, name := range sortedNames(f.Providers) {
		for _, model := range f.Providers[name].Models {
			refs = append(refs, name+"/"+model.ID)
		}
	}
	return refs
}

func sortedNames(providers map[string]Provider) []string {
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func ThinkingLevels() []string { return slices.Clone(thinkingLevels) }
