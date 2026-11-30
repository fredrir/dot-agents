package luaconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fredrir/dot-agents/internal/atomicfile"
	"github.com/fredrir/dot-agents/internal/config"
)

const renderWidth = 100

var luaIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var keywords = []string{
	"and", "break", "do", "else", "elseif", "end", "false", "for", "function", "global", "goto", "if",
	"in", "local", "nil", "not", "or", "repeat", "return", "then", "true", "until", "while",
}

type entry struct {
	key   string
	value any
}

type table []entry

type list []any

func Render(doc Document) ([]byte, error) {
	root := table{{"model", doc.File.Model}}
	if doc.File.Thinking != "" {
		root = append(root, entry{"thinking", doc.File.Thinking})
	}
	providers := make(table, 0, len(doc.File.Providers))
	for _, name := range sortedNames(doc.File.Providers) {
		providers = append(providers, entry{name, providerTable(doc.File.Providers[name])})
	}
	root = append(root, entry{"providers", providers})
	if raw := bytes.TrimSpace(doc.File.Subagents); len(raw) > 0 && string(raw) != "null" {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("subagents: %w", err)
		}
		root = append(root, entry{"subagents", generic(value)})
	}
	if d := doc.Display; d != nil {
		root = append(root, entry{"display", table{
			{"theme", d.Theme},
			{"width", int64(d.Width)},
			{"compact", d.Compact},
			{"reducedMotion", d.ReducedMotion},
			{"thinking", d.Thinking},
			{"tools", d.Tools},
			{"notifications", d.Notifications},
		}})
	}
	if len(doc.Keys) > 0 {
		keys := table{}
		for _, action := range sortedNames(doc.Keys) {
			bindings := list{}
			for _, binding := range doc.Keys[action] {
				bindings = append(bindings, binding)
			}
			keys = append(keys, entry{action, bindings})
		}
		root = append(root, entry{"keys", keys})
	}
	var b strings.Builder
	b.WriteString("return ")
	if err := write(&b, root, 0, len("return ")); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return []byte(b.String()), nil
}

// Write renders doc, checks that it loads, and replaces path; an existing file is kept as path.bak.
func Write(path string, doc Document) (backup string, err error) {
	path = filepath.Clean(path)
	if path == "" || path == "." {
		return "", errors.New("luaconfig: empty path")
	}
	src, err := Render(doc)
	if err != nil {
		return "", err
	}
	if _, err := load(path, src, filepath.Dir(path)); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if old, readErr := os.ReadFile(path); readErr == nil {
		backup = path + ".bak"
		if err := writePrivate(backup, old); err != nil {
			return "", err
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return "", readErr
	}
	return backup, writePrivate(path, src)
}

func writePrivate(path string, data []byte) error {
	if err := atomicfile.WriteFile(path, data); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func providerTable(p config.Provider) table {
	out := table{{"api", p.API}, {"baseUrl", p.BaseURL}}
	if p.APIKey != "" {
		out = append(out, entry{"apiKey", p.APIKey})
	}
	if len(p.Headers) > 0 {
		headers := make(table, 0, len(p.Headers))
		for _, name := range sortedNames(p.Headers) {
			headers = append(headers, entry{name, p.Headers[name]})
		}
		out = append(out, entry{"headers", headers})
	}
	compat := table{}
	if p.Compat.ReasoningContent {
		compat = append(compat, entry{"reasoningContent", true})
	}
	if p.Compat.EncryptedReasoning {
		compat = append(compat, entry{"encryptedReasoning", true})
	}
	if p.Compat.MaxTokens {
		compat = append(compat, entry{"maxTokens", true})
	}
	if len(compat) > 0 {
		out = append(out, entry{"compat", compat})
	}
	models := make(list, 0, len(p.Models))
	for _, m := range p.Models {
		model := table{{"id", m.ID}}
		if m.Name != "" && m.Name != m.ID {
			model = append(model, entry{"name", m.Name})
		}
		if m.ContextWindow > 0 {
			model = append(model, entry{"contextWindow", m.ContextWindow})
		}
		if m.MaxTokens > 0 {
			model = append(model, entry{"maxTokens", m.MaxTokens})
		}
		if len(m.Thinking) > 0 {
			levels := list{}
			for _, level := range m.Thinking {
				levels = append(levels, level)
			}
			model = append(model, entry{"thinking", levels})
		}
		models = append(models, model)
	}
	return append(out, entry{"models", models})
}

func generic(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(table, 0, len(v))
		for _, key := range sortedNames(v) {
			out = append(out, entry{key, generic(v[key])})
		}
		return out
	case []any:
		out := make(list, 0, len(v))
		for _, item := range v {
			out = append(out, generic(item))
		}
		return out
	default:
		return v
	}
}

func write(b *strings.Builder, value any, depth, column int) error {
	if inline, err := inlineValue(value); err != nil {
		return err
	} else if column+len(inline) <= renderWidth || !nested(value) {
		b.WriteString(inline)
		return nil
	}
	indent := strings.Repeat("  ", depth+1)
	b.WriteString("{\n")
	switch v := value.(type) {
	case table:
		for _, field := range v {
			prefix := indent + luaKey(field.key) + " = "
			b.WriteString(prefix)
			if err := write(b, field.value, depth+1, len(prefix)); err != nil {
				return err
			}
			b.WriteString(",\n")
		}
	case list:
		for _, item := range v {
			b.WriteString(indent)
			if err := write(b, item, depth+1, len(indent)); err != nil {
				return err
			}
			b.WriteString(",\n")
		}
	}
	b.WriteString(strings.Repeat("  ", depth) + "}")
	return nil
}

func nested(value any) bool {
	switch v := value.(type) {
	case table:
		return len(v) > 0
	case list:
		return len(v) > 0
	}
	return false
}

func inlineValue(value any) (string, error) {
	switch v := value.(type) {
	case table:
		if len(v) == 0 {
			return "{}", nil
		}
		parts := make([]string, 0, len(v))
		for _, field := range v {
			text, err := inlineValue(field.value)
			if err != nil {
				return "", fmt.Errorf("%s: %w", field.key, err)
			}
			parts = append(parts, luaKey(field.key)+" = "+text)
		}
		return "{ " + strings.Join(parts, ", ") + " }", nil
	case list:
		if len(v) == 0 {
			return "{}", nil
		}
		parts := make([]string, 0, len(v))
		for _, item := range v {
			text, err := inlineValue(item)
			if err != nil {
				return "", err
			}
			parts = append(parts, text)
		}
		return "{ " + strings.Join(parts, ", ") + " }", nil
	case string:
		return quote(v), nil
	case bool:
		return strconv.FormatBool(v), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case json.Number:
		if _, err := strconv.ParseFloat(string(v), 64); err != nil {
			return "", fmt.Errorf("invalid number %q", v)
		}
		return string(v), nil
	case nil:
		return "nil", nil
	default:
		return "", fmt.Errorf("unsupported value %T", value)
	}
}

func luaKey(key string) string {
	if luaIdentifier.MatchString(key) && !slices.Contains(keywords, key) {
		return key
	}
	return "[" + quote(key) + "]"
}

func quote(text string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, `\%03d`, c)
				continue
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func sortedNames[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
