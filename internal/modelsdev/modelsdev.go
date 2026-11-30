package modelsdev

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/atomicfile"
	"github.com/fredrir/dot-agents/internal/config"
)

const (
	URL = "https://models.dev/api.json"

	maxAge       = 24 * time.Hour
	fetchTimeout = 20 * time.Second
	maxBody      = 64 << 20
)

type Provider struct {
	ID      string
	Name    string
	BaseURL string
	API     string
	Env     []string
	Compat  config.Compat
	Models  []Model
}

type Model struct {
	ID               string
	Name             string
	Context          int64
	Thinking         []string
	ReasoningContent bool
	Released         string
	Stable           bool
}

type endpoint struct {
	baseURL string
	api     string
}

// Providers whose models.dev entry has no OpenAI-compatible base URL.
var endpoints = map[string]endpoint{
	"openai":     {"https://api.openai.com/v1", config.APIResponses},
	"google":     {"https://generativelanguage.googleapis.com/v1beta/openai", config.APICompletions},
	"xai":        {"https://api.x.ai/v1", config.APICompletions},
	"groq":       {"https://api.groq.com/openai/v1", config.APICompletions},
	"mistral":    {"https://api.mistral.ai/v1", config.APICompletions},
	"cerebras":   {"https://api.cerebras.ai/v1", config.APICompletions},
	"togetherai": {"https://api.together.xyz/v1", config.APICompletions},
	"deepinfra":  {"https://api.deepinfra.com/v1/openai", config.APICompletions},
}

var local = []Provider{
	{ID: "ollama", Name: "Ollama", BaseURL: "http://127.0.0.1:11434/v1", API: config.APICompletions},
}

func Local() []Provider { return slices.Clone(local) }

func Load(ctx context.Context, cachePath string) ([]Provider, error) {
	if raw, ok := readCache(cachePath, maxAge); ok {
		if providers, err := Parse(raw); err == nil {
			return providers, nil
		}
	}
	raw, fetchErr := fetch(ctx)
	if fetchErr == nil {
		providers, err := Parse(raw)
		if err != nil {
			return nil, err
		}
		if cachePath != "" {
			_ = os.MkdirAll(filepath.Dir(cachePath), 0o700)
			_ = atomicfile.WriteFile(cachePath, raw)
		}
		return providers, nil
	}
	if raw, ok := readCache(cachePath, 0); ok {
		return Parse(raw)
	}
	return nil, fetchErr
}

func readCache(path string, age time.Duration) ([]byte, bool) {
	if path == "" {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil || (age > 0 && time.Since(info.ModTime()) > age) {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	return raw, err == nil && len(raw) > 0
}

func fetch(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dot-agents")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("models.dev: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("models.dev: %s", res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("models.dev: %w", err)
	}
	return raw, nil
}

type rawProvider struct {
	ID     string              `json:"id"`
	Name   string              `json:"name"`
	API    string              `json:"api"`
	Env    []string            `json:"env"`
	Models map[string]rawModel `json:"models"`
}

type rawModel struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	Status      string          `json:"status"`
	ToolCall    bool            `json:"tool_call"`
	ReleaseDate string          `json:"release_date"`
	Interleaved json.RawMessage `json:"interleaved"`
	Reasoning   []struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
	} `json:"reasoning_options"`
	Limit struct {
		Context int64 `json:"context"`
	} `json:"limit"`
}

func Parse(raw []byte) ([]Provider, error) {
	var catalog map[string]rawProvider
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, fmt.Errorf("models.dev: %w", err)
	}
	if len(catalog) == 0 {
		return nil, errors.New("models.dev: empty catalog")
	}
	providers := slices.Clone(local)
	for key, entry := range catalog {
		id := cmp.Or(entry.ID, key)
		if slices.ContainsFunc(local, func(p Provider) bool { return p.ID == id }) {
			continue
		}
		provider, ok := convert(id, entry)
		if !ok {
			continue
		}
		providers = append(providers, provider)
	}
	slices.SortFunc(providers, func(a, b Provider) int { return strings.Compare(a.ID, b.ID) })
	return providers, nil
}

func convert(id string, entry rawProvider) (Provider, bool) {
	if id == "" || strings.Contains(id, "/") {
		return Provider{}, false
	}
	target, known := endpoints[id]
	if !known {
		target = endpoint{baseURL: strings.TrimSpace(entry.API), api: config.APICompletions}
	}
	if !validBaseURL(target.baseURL) {
		return Provider{}, false
	}
	provider := Provider{
		ID: id, Name: cmp.Or(entry.Name, id), BaseURL: target.baseURL, API: target.api,
		Env: entry.Env,
	}
	if id == "openai" {
		provider.Compat.EncryptedReasoning = true
	}
	for key, raw := range entry.Models {
		if model, ok := convertModel(cmp.Or(raw.ID, key), raw); ok {
			provider.Models = append(provider.Models, model)
		}
	}
	SortModels(provider.Models)
	return provider, true
}

func validBaseURL(raw string) bool {
	if raw == "" || strings.Contains(raw, "${") {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func convertModel(id string, raw rawModel) (Model, bool) {
	if id == "" || !raw.ToolCall || raw.Status == "deprecated" || (raw.Type != "" && raw.Type != "chat") {
		return Model{}, false
	}
	model := Model{
		ID: id, Name: cmp.Or(raw.Name, id), Context: raw.Limit.Context, Released: raw.ReleaseDate,
		Stable: raw.Status == "", ReasoningContent: interleavedField(raw.Interleaved) == "reasoning_content",
	}
	levels := config.ThinkingLevels()
	for _, option := range raw.Reasoning {
		if option.Type != "effort" {
			continue
		}
		for _, value := range option.Values {
			if value != "off" && slices.Contains(levels, value) && !slices.Contains(model.Thinking, value) {
				model.Thinking = append(model.Thinking, value)
			}
		}
	}
	slices.SortFunc(model.Thinking, func(a, b string) int {
		return slices.Index(levels, a) - slices.Index(levels, b)
	})
	return model, true
}

func interleavedField(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return ""
	}
	var value struct {
		Field string `json:"field"`
	}
	_ = json.Unmarshal(raw, &value)
	return value.Field
}

func SortModels(models []Model) {
	slices.SortFunc(models, func(a, b Model) int {
		if c := strings.Compare(b.Released, a.Released); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func IsLocal(baseURL string) bool {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	switch parsed.Hostname() {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0":
		return true
	}
	return false
}
