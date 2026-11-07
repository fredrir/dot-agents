package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

// configCmd inspects and creates the configuration dot-agents itself reads.
// Unlike the rest of the CLI it never opens the store.
type configCmd struct {
	Path    configPathCmd    `cmd:"" help:"Print the resolved configuration path and format."`
	Check   configCheckCmd   `cmd:"" help:"Validate configuration and print it without API keys."`
	Init    configInitCmd    `cmd:"" help:"Create a Lua configuration from the example."`
	Example configExampleCmd `cmd:"" help:"Print the example Lua configuration."`
}

type configPathCmd struct{}

func (c *configPathCmd) Run(env) error {
	path, format, err := configsource.Resolve("")
	if err != nil {
		return err
	}
	fmt.Printf("path: %s\nformat: %s\n", path, format)
	return nil
}

type configCheckCmd struct{}

func (c *configCheckCmd) Run(env) error {
	source, err := configsource.Load("")
	if err != nil {
		if source.Path != "" {
			fmt.Printf("path: %s\nformat: %s\n", source.Path, source.Format)
		}
		return err
	}
	if source.Missing {
		return fmt.Errorf("no configuration found at %s (run \"dot-agents config init\")", source.Path)
	}
	if err := validateSource(source); err != nil {
		return err
	}
	fmt.Print(formatConfigCheck(source))
	return nil
}

func validateSource(source configsource.Source) error {
	var problems []error
	if err := source.File.Validate(); err != nil {
		problems = append(problems, err)
	}
	if source.Display != nil {
		if _, err := prefs.Validate(*source.Display); err != nil {
			problems = append(problems, fmt.Errorf("display: %w", err))
		}
	}
	if source.Keys != nil {
		if _, err := keymap.From(source.Keys); err != nil {
			problems = append(problems, fmt.Errorf("keys: %w", err))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s: %w", source.Path, errors.Join(problems...))
	}
	return nil
}

// formatConfigCheck renders everything the config check knows, except literal
// API keys. $ENV and !command specs are shown as written; a literal secret is
// replaced by <literal>.
func formatConfigCheck(source configsource.Source) string {
	var b strings.Builder
	fmt.Fprintf(&b, "path: %s\n", source.Path)
	fmt.Fprintf(&b, "format: %s\n", source.Format)
	fmt.Fprintf(&b, "model: %s\n", emptyDash(source.File.Model))
	fmt.Fprintf(&b, "thinking: %s\n", emptyDash(source.File.Thinking))
	b.WriteString(formatDisplay(source))
	b.WriteString("providers:\n")
	names := make([]string, 0, len(source.File.Providers))
	for name := range source.File.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		provider := source.File.Providers[name]
		fmt.Fprintf(&b, "  %s:\n", name)
		fmt.Fprintf(&b, "    api: %s\n", provider.API)
		fmt.Fprintf(&b, "    baseUrl: %s\n", provider.BaseURL)
		fmt.Fprintf(&b, "    apiKey: %s\n", apiKeySpec(provider.APIKey))
		if len(provider.Headers) > 0 {
			headers := make([]string, 0, len(provider.Headers))
			for header := range provider.Headers {
				headers = append(headers, header)
			}
			sort.Strings(headers)
			fmt.Fprintf(&b, "    headers: %s\n", strings.Join(headers, ", "))
		}
		compat := providerCompat(provider.Compat)
		if compat != "" {
			fmt.Fprintf(&b, "    compat: %s\n", compat)
		}
		b.WriteString("    models:\n")
		for _, model := range provider.Models {
			fmt.Fprintf(&b, "      %s", model.ID)
			if model.Name != "" && model.Name != model.ID {
				fmt.Fprintf(&b, " (%s)", model.Name)
			}
			if model.ContextWindow > 0 {
				fmt.Fprintf(&b, " context=%d", model.ContextWindow)
			}
			if model.MaxTokens > 0 {
				fmt.Fprintf(&b, " maxTokens=%d", model.MaxTokens)
			}
			if len(model.Thinking) > 0 {
				fmt.Fprintf(&b, " thinking=%s", strings.Join(model.Thinking, ","))
			}
			b.WriteByte('\n')
		}
	}
	if raw := strings.TrimSpace(string(source.File.Subagents)); raw != "" && raw != "null" {
		fmt.Fprintf(&b, "subagents: %s\n", raw)
	}
	if len(source.Warnings) > 0 {
		b.WriteString("warnings:\n")
		for _, warning := range source.Warnings {
			fmt.Fprintf(&b, "  %s\n", warning)
		}
	}
	return b.String()
}

func formatDisplay(source configsource.Source) string {
	if source.Display == nil && source.Keys == nil {
		return "display: defaults\nkeys: defaults\n"
	}
	var b strings.Builder
	if source.Display == nil {
		b.WriteString("display: nil (keep display.json/defaults)\n")
	} else {
		d := source.Display
		fmt.Fprintf(&b, "display: theme=%s width=%d compact=%t reducedMotion=%t thinking=%t tools=%t notifications=%t\n",
			d.Theme, d.Width, d.Compact, d.ReducedMotion, d.Thinking, d.Tools, d.Notifications)
	}
	b.WriteString("keys:\n")
	keys := source.Keys
	if keys == nil {
		keys = source.Display.Keybindings
	}
	actions := make([]string, 0, len(keys))
	for action := range keys {
		actions = append(actions, action)
	}
	sort.Strings(actions)
	if len(actions) == 0 {
		b.WriteString("  defaults\n")
	}
	for _, action := range actions {
		bindings := keys[action]
		value := strings.Join(bindings, ", ")
		if len(bindings) == 0 {
			value = "(disabled)"
		}
		fmt.Fprintf(&b, "  %s: %s\n", action, value)
	}
	return b.String()
}

func apiKeySpec(spec string) string {
	switch {
	case strings.TrimSpace(spec) == "":
		return "(none)"
	case strings.HasPrefix(spec, "$"), strings.HasPrefix(spec, "!"):
		return spec
	default:
		return "<literal>"
	}
}

func providerCompat(compat config.Compat) string {
	var values []string
	if compat.ReasoningContent {
		values = append(values, "reasoningContent")
	}
	if compat.EncryptedReasoning {
		values = append(values, "encryptedReasoning")
	}
	if compat.MaxTokens {
		values = append(values, "maxTokens")
	}
	return strings.Join(values, ", ")
}

type configInitCmd struct {
	Force bool `help:"Overwrite an existing Lua configuration."`
}

func (c *configInitCmd) Run(env) error {
	path, err := configsource.InitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		if !c.Force {
			return fmt.Errorf("%s already exists; pass --force to overwrite", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	warnInitPrecedence(path)
	if err := writeInit(path, []byte(luaconfig.Example)); err != nil {
		return err
	}
	fmt.Printf("created %s (0600)\n\nnext:\n  $EDITOR %s\n  dot-agents config check\n", path, path)
	return nil
}

// warnInitPrecedence explains which file dot-agents will actually read after
// creation. DOT_AGENTS_CONFIG is the only case where a new init.lua can lose.
func warnInitPrecedence(path string) {
	if explicit := strings.TrimSpace(os.Getenv(config.EnvConfig)); explicit != "" {
		if filepath.Clean(explicit) != filepath.Clean(path) {
			fmt.Fprintf(os.Stderr, "warning: %s=%s takes precedence over %s\n", config.EnvConfig, explicit, path)
		}
		return
	}
	dir, err := configsource.ConfigDir()
	if err != nil {
		return
	}
	settings := filepath.Join(dir, "settings.json")
	if _, err := os.Stat(settings); err == nil {
		fmt.Fprintf(os.Stderr, "warning: %s exists; %s takes precedence\n", settings, path)
	}
}

// writeInit writes the example atomically with mode 0600, creating the config
// directory with 0700. It is deliberately not config.Save: Lua source is not
// JSON, and an explicit --force replacement must not inherit old permissions.
func writeInit(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file in %s: %w", dir, err)
	}
	name := temp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(name)
		}
	}()
	if err = temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set mode on %s: %w", name, err)
	}
	if _, err = temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err = temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync %s: %w", name, err)
	}
	if err = temp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", name, err)
	}
	if err = os.Rename(name, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	if directory, openErr := os.Open(dir); openErr == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}

type configExampleCmd struct{}

func (c *configExampleCmd) Run(env) error {
	if _, err := fmt.Print(luaconfig.Example); err != nil {
		return err
	}
	if !strings.HasSuffix(luaconfig.Example, "\n") {
		_, err := fmt.Println()
		return err
	}
	return nil
}

func emptyDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}
