package models

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/llm/openai"
)

const keyCommandTimeout = 30 * time.Second

// Init is what a parent hands a native child: the config subset it needs and already resolved keys.
type Init struct {
	File config.File       `json:"file"`
	Keys map[string]string `json:"keys"`
}

type Catalog struct {
	file config.File

	mu        sync.Mutex
	keys      map[string]string
	providers map[string]llm.Provider
}

func New(file config.File, keys map[string]string) *Catalog {
	resolved := map[string]string{}
	for name, key := range keys {
		resolved[name] = key
	}
	return &Catalog{file: file, keys: resolved, providers: map[string]llm.Provider{}}
}

func FromInit(raw json.RawMessage) (*Catalog, error) {
	var init Init
	if err := json.Unmarshal(raw, &init); err != nil {
		return nil, fmt.Errorf("decode init: %w", err)
	}
	return New(init.File, init.Keys), nil
}

func (c *Catalog) File() config.File { return c.file }

func (c *Catalog) Default() string { return c.file.Model }

func (c *Catalog) DefaultThinking() string { return c.file.Thinking }

func (c *Catalog) Refs() []string { return c.file.Refs() }

func (c *Catalog) Resolve(ref string) (llm.Model, error) {
	ref = cmp.Or(ref, c.file.Model)
	provider, model, err := c.file.Lookup(ref)
	if err != nil {
		return llm.Model{}, err
	}
	name, _, _ := strings.Cut(ref, "/")
	client, err := c.provider(name, provider)
	if err != nil {
		return llm.Model{}, err
	}
	return llm.Model{
		Ref: ref, ID: model.ID, Name: cmp.Or(model.Name, model.ID), Provider: client,
		ContextWindow: model.ContextWindow, MaxTokens: model.MaxTokens, Thinking: slices.Clone(model.Thinking),
	}, nil
}

func (c *Catalog) provider(name string, provider config.Provider) (llm.Provider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if client, ok := c.providers[name]; ok {
		return client, nil
	}
	key, err := c.keyLocked(context.Background(), name, provider)
	if err != nil {
		return nil, err
	}
	cfg := openai.Config{
		BaseURL: provider.BaseURL, APIKey: key, Headers: provider.Headers,
		Compat: openai.Compat{
			ReasoningContent:   provider.Compat.ReasoningContent,
			EncryptedReasoning: provider.Compat.EncryptedReasoning,
			MaxTokens:          provider.Compat.MaxTokens,
		},
	}
	var client llm.Provider
	switch provider.API {
	case config.APICompletions:
		client = openai.NewCompletions(cfg)
	default:
		client = openai.NewResponses(cfg)
	}
	c.providers[name] = client
	return client, nil
}

func (c *Catalog) keyLocked(ctx context.Context, name string, provider config.Provider) (string, error) {
	if key, ok := c.keys[name]; ok {
		return key, nil
	}
	key, err := resolveKey(ctx, provider.APIKey)
	if err != nil {
		return "", fmt.Errorf("providers/%s/apiKey: %w", name, err)
	}
	c.keys[name] = key
	return key, nil
}

// Init packs the providers behind refs for a child, resolving their keys here so the child never runs key commands.
func (c *Catalog) Init(ctx context.Context, refs ...string) (Init, error) {
	file := config.File{Model: c.file.Model, Thinking: c.file.Thinking, Providers: map[string]config.Provider{}}
	keys := map[string]string{}
	for _, ref := range append(refs, c.file.Model) {
		if ref == "" {
			continue
		}
		name, _, _ := strings.Cut(ref, "/")
		provider, ok := c.file.Providers[name]
		if !ok {
			return Init{}, fmt.Errorf("unknown provider %s", name)
		}
		c.mu.Lock()
		key, err := c.keyLocked(ctx, name, provider)
		c.mu.Unlock()
		if err != nil {
			return Init{}, err
		}
		provider.APIKey = ""
		file.Providers[name] = provider
		keys[name] = key
	}
	return Init{File: file, Keys: keys}, nil
}

func resolveKey(ctx context.Context, spec string) (string, error) {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "":
		return "", nil
	case strings.HasPrefix(spec, "!"):
		return runKeyCommand(ctx, strings.TrimSpace(spec[1:]))
	case strings.HasPrefix(spec, "$"):
		name := strings.Trim(spec[1:], "{}")
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			return "", fmt.Errorf("env %s is empty", name)
		}
		return value, nil
	default:
		return spec, nil
	}
}

func runKeyCommand(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, keyCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("key command failed: %w", err)
	}
	key := strings.TrimSpace(string(out))
	if key == "" {
		return "", fmt.Errorf("key command printed nothing")
	}
	return key, nil
}
