package luaconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

var (
	topFields = []string{"display", "keys", "model", "providers", "subagents", "thinking"}

	providerFields = []string{"api", "apiKey", "baseUrl", "compat", "headers", "models"}

	compatFields = []string{"encryptedReasoning", "maxTokens", "reasoningContent"}

	modelFields = []string{"contextWindow", "id", "maxTokens", "name", "thinking"}

	displayFields = []string{
		"compact", "keybindings", "notifications", "reducedMotion", "theme",
		"thinking", "tools", "width",
	}

	validActions = func() []string {
		actions := keymap.Default().Actions()
		names := make([]string, len(actions))
		for i, action := range actions {
			names[i] = string(action)
		}
		sort.Strings(names)
		return names
	}()
)

type decodeState struct {
	name     string
	problems []error
	warnings []string
}

func decodeDocument(name string, raw []byte) (Document, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var root any
	if err := decoder.Decode(&root); err != nil {
		return Document{}, fmt.Errorf("%s: decode Lua output: %w", name, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return Document{}, fmt.Errorf("%s: decode Lua output: trailing value", name)
		}
		return Document{}, fmt.Errorf("%s: decode Lua output: %w", name, err)
	}
	object, ok := root.(map[string]any)
	if !ok {
		return Document{}, fmt.Errorf("%s: Lua output is not an object", name)
	}

	d := &decodeState{name: name}
	d.checkFields(object, topFields, "")

	var file config.File
	if value, ok := object["model"]; ok {
		file.Model = d.string(value, "model")
	}
	if value, ok := object["thinking"]; ok {
		file.Thinking = d.string(value, "thinking")
	}
	if value, ok := object["providers"]; ok {
		file.Providers = d.providers(value, "providers")
	}
	if value, ok := object["subagents"]; ok {
		encoded, err := marshalJSON(normalizeNumbers(value))
		switch {
		case err != nil:
			d.add("subagents", "encode: %v", err)
		default:
			file.Subagents = encoded
			_, warnings := config.Parse(encoded)
			for _, warning := range warnings {
				d.warnings = append(d.warnings, name+": "+warning)
			}
		}
	}

	var display *prefs.Display
	var keys map[string][]string
	if value, ok := object["display"]; ok {
		display = d.display(value, "display")
	}
	if value, ok := object["keys"]; ok {
		keys = d.keys(value, "keys")
	}
	keys = mergeKeys(displayKeybindings(display), keys)
	if display != nil {
		display.Keybindings = cloneKeys(keys)
	}

	if display != nil {
		normalized, err := prefs.Validate(*display)
		if err != nil {
			d.add("display", "%v", err)
		} else {
			display = &normalized
		}
	}
	if _, err := keymap.From(keys); err != nil {
		d.add("keys", "%v", err)
	}
	for _, problem := range flatten(file.Validate()) {
		d.problems = append(d.problems, problem)
	}

	document := Document{File: file, Display: display, Keys: keys, Warnings: d.warnings}
	if len(d.problems) == 0 {
		return document, nil
	}
	return Document{}, d.join()
}

func (d *decodeState) checkFields(object map[string]any, allowed []string, path string) {
	var unknown []string
	for key := range object {
		if !contains(allowed, key) {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		if path == "" {
			d.problems = append(d.problems, fmt.Errorf(
				"unknown top-level field %q; valid fields: %s", key, strings.Join(allowed, ", "),
			))
			continue
		}
		d.add(field(path, key), "unknown field %q; valid fields: %s", key, strings.Join(allowed, ", "))
	}
}

func (d *decodeState) providers(value any, path string) map[string]config.Provider {
	object, ok := d.object(value, path)
	if !ok {
		return nil
	}
	providers := make(map[string]config.Provider, len(object))
	for _, name := range sortedKeys(object) {
		at := field(path, name)
		provider, ok := d.object(object[name], at)
		if !ok {
			continue
		}
		providers[name] = d.provider(provider, at)
	}
	return providers
}

func (d *decodeState) provider(object map[string]any, path string) config.Provider {
	d.checkFields(object, providerFields, path)
	var provider config.Provider
	if value, ok := object["api"]; ok {
		provider.API = d.string(value, field(path, "api"))
	}
	if value, ok := object["baseUrl"]; ok {
		provider.BaseURL = d.string(value, field(path, "baseUrl"))
	}
	if value, ok := object["apiKey"]; ok {
		provider.APIKey = d.string(value, field(path, "apiKey"))
	}
	if value, ok := object["headers"]; ok {
		provider.Headers = d.stringMap(value, field(path, "headers"))
	}
	if value, ok := object["compat"]; ok {
		provider.Compat = d.compat(value, field(path, "compat"))
	}
	if value, ok := object["models"]; ok {
		provider.Models = d.models(value, field(path, "models"))
	}
	return provider
}

func (d *decodeState) compat(value any, path string) config.Compat {
	object, ok := d.object(value, path)
	if !ok {
		return config.Compat{}
	}
	d.checkFields(object, compatFields, path)
	var compat config.Compat
	if value, ok := object["reasoningContent"]; ok {
		compat.ReasoningContent = d.boolean(value, field(path, "reasoningContent"))
	}
	if value, ok := object["encryptedReasoning"]; ok {
		compat.EncryptedReasoning = d.boolean(value, field(path, "encryptedReasoning"))
	}
	if value, ok := object["maxTokens"]; ok {
		compat.MaxTokens = d.boolean(value, field(path, "maxTokens"))
	}
	return compat
}

func (d *decodeState) models(value any, path string) []config.Model {
	items, ok := d.array(value, path)
	if !ok {
		return nil
	}
	models := make([]config.Model, 0, len(items))
	for i, item := range items {
		at := index(path, i)
		object, ok := d.object(item, at)
		if !ok {
			continue
		}
		models = append(models, d.model(object, at))
	}
	return models
}

func (d *decodeState) model(object map[string]any, path string) config.Model {
	d.checkFields(object, modelFields, path)
	var model config.Model
	if value, ok := object["id"]; ok {
		model.ID = d.string(value, field(path, "id"))
	}
	if value, ok := object["name"]; ok {
		model.Name = d.string(value, field(path, "name"))
	}
	if value, ok := object["contextWindow"]; ok {
		model.ContextWindow = d.integer(value, field(path, "contextWindow"))
	}
	if value, ok := object["maxTokens"]; ok {
		model.MaxTokens = d.integer(value, field(path, "maxTokens"))
	}
	if value, ok := object["thinking"]; ok {
		model.Thinking = d.strings(value, field(path, "thinking"))
	}
	return model
}

func (d *decodeState) display(value any, path string) *prefs.Display {
	object, ok := d.object(value, path)
	if !ok {
		return nil
	}
	d.checkFields(object, displayFields, path)
	display := prefs.Defaults()
	if value, ok := object["theme"]; ok {
		display.Theme = d.string(value, field(path, "theme"))
	}
	if value, ok := object["width"]; ok {
		width := d.integer(value, field(path, "width"))
		if int64(int(width)) != width {
			d.add(field(path, "width"), "is out of range")
		} else {
			display.Width = int(width)
		}
	}
	if value, ok := object["compact"]; ok {
		display.Compact = d.boolean(value, field(path, "compact"))
	}
	if value, ok := object["reducedMotion"]; ok {
		display.ReducedMotion = d.boolean(value, field(path, "reducedMotion"))
	}
	if value, ok := object["thinking"]; ok {
		display.Thinking = d.boolean(value, field(path, "thinking"))
	}
	if value, ok := object["tools"]; ok {
		display.Tools = d.boolean(value, field(path, "tools"))
	}
	if value, ok := object["notifications"]; ok {
		display.Notifications = d.boolean(value, field(path, "notifications"))
	}
	if value, ok := object["keybindings"]; ok {
		display.Keybindings = d.keys(value, field(path, "keybindings"))
	}
	return &display
}

func (d *decodeState) keys(value any, path string) map[string][]string {
	object, ok := d.object(value, path)
	if !ok {
		return nil
	}
	keys := make(map[string][]string, len(object))
	for _, action := range sortedKeys(object) {
		at := field(path, action)
		if _, ok := keymap.Lookup(action); !ok {
			d.add(at, "unknown action %q (valid actions: %s)", action, strings.Join(validActions, ", "))
			continue
		}
		items, ok := d.array(object[action], at)
		if !ok {
			continue
		}
		bindings := make([]string, 0, len(items))
		valid := true
		for i, item := range items {
			binding, ok := item.(string)
			if !ok {
				d.add(index(at, i), "must be a string, got %s", jsonType(item))
				valid = false
				continue
			}
			bindings = append(bindings, binding)
		}
		if valid {
			keys[action] = bindings
		}
	}
	return keys
}

func (d *decodeState) stringMap(value any, path string) map[string]string {
	object, ok := d.object(value, path)
	if !ok {
		return nil
	}
	values := make(map[string]string, len(object))
	for _, key := range sortedKeys(object) {
		values[key] = d.string(object[key], field(path, key))
	}
	return values
}

func (d *decodeState) strings(value any, path string) []string {
	items, ok := d.array(value, path)
	if !ok {
		return nil
	}
	values := make([]string, 0, len(items))
	for i, item := range items {
		text, ok := item.(string)
		if !ok {
			d.add(index(path, i), "must be a string, got %s", jsonType(item))
			continue
		}
		values = append(values, text)
	}
	return values
}

func (d *decodeState) string(value any, path string) string {
	text, ok := value.(string)
	if !ok {
		d.add(path, "must be a string, got %s", jsonType(value))
		return ""
	}
	return text
}

func (d *decodeState) boolean(value any, path string) bool {
	flag, ok := value.(bool)
	if !ok {
		d.add(path, "must be a boolean, got %s", jsonType(value))
		return false
	}
	return flag
}

func (d *decodeState) integer(value any, path string) int64 {
	number, ok := value.(json.Number)
	if !ok {
		d.add(path, "must be an integer, got %s", jsonType(value))
		return 0
	}
	if integer, err := number.Int64(); err == nil {
		return integer
	}
	// Lua 5.5 has integer numbers, but arithmetic such as 2^20 produces a
	// float. Accept an integral float representation as an integer.
	float, err := number.Float64()
	if err == nil && math.Trunc(float) == float && float >= math.MinInt64 && float <= math.MaxInt64 {
		return int64(float)
	}
	d.add(path, "must be an integer, got %s", number.String())
	return 0
}

func (d *decodeState) object(value any, path string) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		d.add(path, "must be a table, got %s", jsonType(value))
		return nil, false
	}
	return object, true
}

// array accepts an empty Lua table: the harness serializes every empty table as
// {}, because an empty Lua table is both an empty object and an empty array.
func (d *decodeState) array(value any, path string) ([]any, bool) {
	switch typed := value.(type) {
	case []any:
		return typed, true
	case map[string]any:
		if len(typed) == 0 {
			return nil, true
		}
	}
	d.add(path, "must be an array, got %s", jsonType(value))
	return nil, false
}

func (d *decodeState) add(path, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if path != "" {
		message = path + ": " + message
	}
	d.problems = append(d.problems, errors.New(message))
}

func (d *decodeState) join() error {
	problems := make([]error, 0, len(d.problems))
	for _, problem := range d.problems {
		problems = append(problems, fmt.Errorf("%s: %w", d.name, problem))
	}
	return errors.Join(problems...)
}

// normalizeNumbers turns an integral Lua float such as 2^2 (serialized as
// "4.0") into an integer, so settings that expect integers do not warn about a
// mathematically integral value. Non-integral floats are left alone.
func normalizeNumbers(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if _, err := typed.Int64(); err == nil {
			return typed
		}
		float, err := typed.Float64()
		if err == nil && math.Trunc(float) == float && float >= math.MinInt64 && float <= math.MaxInt64 {
			return json.Number(strconv.FormatInt(int64(float), 10))
		}
		return typed
	case []any:
		normalized := make([]any, len(typed))
		for i, item := range typed {
			normalized[i] = normalizeNumbers(item)
		}
		return normalized
	case map[string]any:
		normalized := make(map[string]any, len(typed))
		for key, item := range typed {
			normalized[key] = normalizeNumbers(item)
		}
		return normalized
	default:
		return value
	}
}

// marshalJSON keeps subagents raw JSON close to what the user wrote: in
// particular it does not escape <, > and & as HTML.
func marshalJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

func displayKeybindings(display *prefs.Display) map[string][]string {
	if display == nil {
		return nil
	}
	return display.Keybindings
}

func mergeKeys(base, overrides map[string][]string) map[string][]string {
	if len(base) == 0 && len(overrides) == 0 {
		return nil
	}
	merged := make(map[string][]string, len(base)+len(overrides))
	for action, keys := range base {
		merged[action] = cloneBindings(keys)
	}
	for action, keys := range overrides {
		merged[action] = cloneBindings(keys)
	}
	return merged
}

func cloneKeys(keys map[string][]string) map[string][]string {
	if keys == nil {
		return nil
	}
	clone := make(map[string][]string, len(keys))
	for action, bindings := range keys {
		clone[action] = cloneBindings(bindings)
	}
	return clone
}

func flatten(err error) []error {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var problems []error
		for _, child := range joined.Unwrap() {
			problems = append(problems, flatten(child)...)
		}
		return problems
	}
	return []error{err}
}

func jsonType(value any) string {
	switch value.(type) {
	case nil:
		return "nil"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "table"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func field(path, key string) string {
	if path == "" {
		return key
	}
	if identifier(key) {
		return path + "." + key
	}
	return path + "[" + strconv.Quote(key) + "]"
}

func index(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}

func identifier(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == '-':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// cloneBindings preserves a non-nil empty slice: an empty binding list means
// "disable this action", while nil means "not overridden".
func cloneBindings(bindings []string) []string {
	if bindings == nil {
		return nil
	}
	clone := make([]string, len(bindings))
	copy(clone, bindings)
	return clone
}
