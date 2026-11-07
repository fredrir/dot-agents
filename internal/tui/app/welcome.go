package app

import (
	"path/filepath"
	"strings"

	"github.com/fredrir/dot-agents/internal/config"
)

func (m *Model) file() config.File {
	if m.deps.Catalog == nil {
		return config.File{}
	}
	return m.deps.Catalog.File()
}

func (m *Model) fileThinking() string {
	return m.file().Thinking
}

func (m *Model) defaultRef() string {
	ref := strings.TrimSpace(m.deps.Model)
	if ref == "" {
		ref = strings.TrimSpace(m.file().Model)
	}
	return ref
}

func (m *Model) modelName(ref string) string {
	if ref == "" {
		return ""
	}
	file := m.file()
	if _, model, err := file.Lookup(ref); err == nil {
		return firstNonEmpty(model.Name, model.ID, ref)
	}
	if _, id, ok := strings.Cut(ref, "/"); ok {
		return id
	}
	return ref
}

func providerOf(ref string) string {
	provider, _, ok := strings.Cut(ref, "/")
	if !ok {
		return ""
	}
	return provider
}

func (m *Model) version() string {
	if m.deps.Version != "" {
		return m.deps.Version
	}
	return "dev"
}

func (m *Model) configPath() string {
	if m.deps.ConfigPath != "" {
		return m.deps.ConfigPath
	}
	if m.deps.ConfigDir != "" {
		return filepath.Join(m.deps.ConfigDir, "settings.json")
	}
	if path, err := config.DefaultPath(); err == nil {
		return path
	}
	return ""
}
