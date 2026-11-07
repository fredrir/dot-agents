package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

type configCmd struct {
	Path    configPathCmd    `cmd:"" help:"Print the resolved configuration path and format."`
	Check   configCheckCmd   `cmd:"" help:"Validate configuration and print it without API keys."`
	Init    configInitCmd    `cmd:"" help:"Create a Lua configuration from the example."`
	Example configExampleCmd `cmd:"" help:"Print the example Lua configuration."`
}

type configFlag struct {
	Config string `help:"Configuration file to use." type:"path" placeholder:"PATH"`
}

type configPathCmd struct {
	configFlag
	JSON bool `help:"Print the path and format as JSON."`
}

func (c *configPathCmd) Run(env) error {
	path, format, err := configsource.Resolve(c.Config)
	if err != nil {
		return err
	}
	if c.JSON {
		return printJSON(pathReport{Path: path, Format: string(format)})
	}
	fmt.Printf("path: %s\nformat: %s\n", path, format)
	return nil
}

type pathReport struct {
	Path   string `json:"path"`
	Format string `json:"format"`
}

type configCheckCmd struct {
	configFlag
	JSON bool `help:"Print a machine-readable report; literal API keys stay masked."`
}

var errInvalidConfig = errors.New("configuration is invalid")

func (c *configCheckCmd) Run(env) error {
	source, loadErr := configsource.Load(c.Config)
	var warnings []string
	var problems []error
	if loadErr != nil {
		problems = append(problems, loadErr)
	} else {
		warnings, problems = checkSource(source)
	}
	source.Warnings = append(source.Warnings, warnings...)

	if c.JSON {
		if err := printJSON(newCheckReport(source, problems)); err != nil {
			return err
		}
		if len(problems) > 0 {
			return errInvalidConfig
		}
		return nil
	}
	if loadErr != nil {
		if source.Path != "" {
			fmt.Printf("path: %s\nformat: %s\n", source.Path, source.Format)
		}
		return loadErr
	}
	if source.Missing {
		return missingConfigError(source.Path)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s: %w", source.Path, errors.Join(problems...))
	}
	fmt.Print(formatConfigCheck(source))
	return nil
}

func missingConfigError(path string) error {
	return fmt.Errorf("no configuration found at %s (run \"dot-agents config init\")", path)
}

func checkSource(source configsource.Source) (warnings []string, problems []error) {
	if source.Missing {
		return nil, []error{missingConfigError(source.Path)}
	}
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
	subagentWarnings, subagentProblems := validateSubagents(source.File)
	warnings = append(warnings, subagentWarnings...)
	problems = append(problems, subagentProblems...)
	return warnings, problems
}

func validateSubagents(file config.File) (warnings []string, problems []error) {
	settings, _ := config.Parse(file.Subagents)
	model := cmp.Or(settings.DefaultModel, file.Model)
	thinking := cmp.Or(settings.DefaultThinking, file.Thinking)
	if settings.DefaultModel != "" {
		if _, _, err := file.Lookup(settings.DefaultModel); err != nil {
			problems = append(problems, fmt.Errorf("subagents/defaultModel: %w", err))
			return warnings, problems
		}
	}
	if thinking == "" || thinking == "off" {
		return warnings, problems
	}
	_, target, err := file.Lookup(model)
	if err != nil {
		return warnings, problems
	}
	if slices.Contains(target.Thinking, thinking) {
		return warnings, problems
	}
	allowed := "none advertised"
	if len(target.Thinking) > 0 {
		allowed = strings.Join(target.Thinking, ", ")
	}
	label := "thinking"
	if settings.DefaultThinking != "" {
		label = "subagents/defaultThinking"
	}
	warnings = append(warnings, fmt.Sprintf(
		"%s: %s is not allowed by model %s (thinking: %s); reasoning effort is disabled",
		label, thinking, model, allowed))
	return warnings, problems
}

type checkReport struct {
	Path      string                   `json:"path"`
	Format    string                   `json:"format"`
	Valid     bool                     `json:"valid"`
	Missing   bool                     `json:"missing,omitempty"`
	Model     string                   `json:"model,omitempty"`
	Thinking  string                   `json:"thinking,omitempty"`
	Providers map[string]checkProvider `json:"providers,omitempty"`
	Subagents json.RawMessage          `json:"subagents,omitempty"`
	Display   *prefs.Display           `json:"display,omitempty"`
	Keys      map[string][]string      `json:"keys,omitempty"`
	Warnings  []string                 `json:"warnings,omitempty"`
	Errors    []string                 `json:"errors,omitempty"`
}

type checkProvider struct {
	API     string       `json:"api"`
	BaseURL string       `json:"baseUrl"`
	APIKey  string       `json:"apiKey"`
	Headers []string     `json:"headers,omitempty"`
	Compat  []string     `json:"compat,omitempty"`
	Models  []checkModel `json:"models"`
}

type checkModel struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	ContextWindow int64    `json:"contextWindow,omitempty"`
	MaxTokens     int64    `json:"maxTokens,omitempty"`
	Thinking      []string `json:"thinking,omitempty"`
}

func newCheckReport(source configsource.Source, problems []error) checkReport {
	report := checkReport{
		Path: source.Path, Format: string(source.Format), Valid: len(problems) == 0,
		Missing: source.Missing, Model: source.File.Model, Thinking: source.File.Thinking,
		Warnings: source.Warnings, Display: source.Display, Keys: source.Keys,
	}
	for _, problem := range problems {
		report.Errors = append(report.Errors, errorMessages(problem)...)
	}
	if len(source.File.Providers) > 0 {
		report.Providers = make(map[string]checkProvider, len(source.File.Providers))
		for name, provider := range source.File.Providers {
			report.Providers[name] = newCheckProvider(provider)
		}
	}
	if subagents, ok := subagentSettings(source.File); ok {
		report.Subagents = subagents
	}
	return report
}

func newCheckProvider(provider config.Provider) checkProvider {
	check := checkProvider{
		API: provider.API, BaseURL: provider.BaseURL, APIKey: apiKeySpec(provider.APIKey),
		Headers: sortedKeys(provider.Headers), Compat: providerCompat(provider.Compat),
		Models: make([]checkModel, 0, len(provider.Models)),
	}
	for _, model := range provider.Models {
		check.Models = append(check.Models, checkModel{
			ID: model.ID, Name: model.Name, ContextWindow: model.ContextWindow,
			MaxTokens: model.MaxTokens, Thinking: model.Thinking,
		})
	}
	return check
}

func subagentSettings(file config.File) (json.RawMessage, bool) {
	raw := strings.TrimSpace(string(file.Subagents))
	if raw == "" || raw == "null" {
		return nil, false
	}
	return json.RawMessage(raw), true
}

func errorMessages(err error) []string {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		messages := make([]string, 0, len(joined.Unwrap()))
		for _, item := range joined.Unwrap() {
			messages = append(messages, errorMessages(item)...)
		}
		return messages
	}
	return []string{err.Error()}
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("encode JSON: %w", err)
	}
	return nil
}

func formatConfigCheck(source configsource.Source) string {
	var b strings.Builder
	fmt.Fprintf(&b, "path: %s\n", source.Path)
	fmt.Fprintf(&b, "format: %s\n", source.Format)
	fmt.Fprintf(&b, "model: %s\n", emptyDash(source.File.Model))
	fmt.Fprintf(&b, "thinking: %s\n", emptyDash(source.File.Thinking))
	b.WriteString(formatDisplay(source))
	b.WriteString("providers:\n")
	for _, name := range sortedKeys(source.File.Providers) {
		provider := source.File.Providers[name]
		fmt.Fprintf(&b, "  %s:\n", name)
		fmt.Fprintf(&b, "    api: %s\n", provider.API)
		fmt.Fprintf(&b, "    baseUrl: %s\n", provider.BaseURL)
		fmt.Fprintf(&b, "    apiKey: %s\n", apiKeySpec(provider.APIKey))
		if len(provider.Headers) > 0 {
			fmt.Fprintf(&b, "    headers: %s\n", strings.Join(sortedKeys(provider.Headers), ", "))
		}
		if compat := providerCompat(provider.Compat); len(compat) > 0 {
			fmt.Fprintf(&b, "    compat: %s\n", strings.Join(compat, ", "))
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
	actions := sortedKeys(keys)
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

func providerCompat(compat config.Compat) []string {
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
	return values
}

type configInitCmd struct {
	configFlag
	Force bool `help:"Overwrite an existing Lua configuration."`
}

func (c *configInitCmd) Run(env) error {
	path, err := configsource.InitPath(c.Config)
	if err != nil {
		return err
	}
	if problem := initTargetProblem(path); problem != nil {
		return problem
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
	fmt.Printf("created %s (0600)\n\nnext:\n  $EDITOR %s\n  dot-agents config check --config %s\n", path, path, path)
	return nil
}

func initTargetProblem(path string) error {
	if luaconfig.IsLua(path) {
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s is not a Lua configuration; config init writes Lua", path)
	}
	if strings.EqualFold(filepath.Ext(path), ".json") {
		return fmt.Errorf("%s looks like JSON; config init writes Lua, choose a .lua path", path)
	}
	return nil
}

func warnInitPrecedence(path string) {
	if explicit := strings.TrimSpace(os.Getenv(config.EnvConfig)); explicit != "" {
		if filepath.Clean(configsource.Expand(explicit)) != filepath.Clean(path) {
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

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
