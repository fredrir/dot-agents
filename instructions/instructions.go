package instructions

import (
	"embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template"
)

//go:embed *.md
var files embed.FS

var (
	marker = regexp.MustCompile(`(?m)^[ \t]*<!--\s*key:\s*([A-Za-z0-9_.-]+)\s*-->[ \t]*$`)
	values map[string]string
	cache  sync.Map
)

func init() {
	entries, err := files.ReadDir(".")
	if err != nil {
		panic(fmt.Sprintf("instructions: read embedded files: %v", err))
	}
	values = make(map[string]string)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "README.md" {
			continue
		}
		raw, err := files.ReadFile(entry.Name())
		if err != nil {
			panic(fmt.Sprintf("instructions: read %s: %v", entry.Name(), err))
		}
		parseFile(entry.Name(), string(raw))
	}
	if len(values) == 0 {
		panic("instructions: no definitions found")
	}
}

func parseFile(name, content string) {
	content = strings.TrimPrefix(content, "\ufeff")
	matches := marker.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		panic(fmt.Sprintf("instructions: %s has no <!-- key: ... --> definitions", name))
	}
	for i, match := range matches {
		key := content[match[2]:match[3]]
		end := len(content)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		body := strings.TrimSpace(content[match[1]:end])
		if body == "" {
			panic(fmt.Sprintf("instructions: %s: key %s is empty", name, key))
		}
		if _, duplicate := values[key]; duplicate {
			panic(fmt.Sprintf("instructions: %s: duplicate key %s", name, key))
		}
		values[key] = body
	}
}

func Has(key string) bool {
	_, ok := values[key]
	return ok
}

func Keys() []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

func Text(key string) string {
	value, ok := values[key]
	if !ok {
		panic("instructions: unknown key " + key)
	}
	return value
}

func Render(key string, data any) string {
	value := Text(key)
	var parsed *template.Template
	if cached, ok := cache.Load(key); ok {
		parsed = cached.(*template.Template)
	} else {
		var err error
		parsed, err = template.New(key).Option("missingkey=error").Parse(value)
		if err != nil {
			panic(fmt.Sprintf("instructions: parse %s: %v", key, err))
		}
		cache.Store(key, parsed)
	}
	var out strings.Builder
	if err := parsed.Execute(&out, data); err != nil {
		panic(fmt.Sprintf("instructions: render %s: %v", key, err))
	}
	return out.String()
}
