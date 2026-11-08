package luaconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

type Document struct {
	File     config.File
	Display  *prefs.Display
	Keys     map[string][]string
	Warnings []string
}

var ErrNoInterpreter = errors.New("luaconfig: Lua 5.5 interpreter not found")

var ErrInterpreterVersion = errors.New("luaconfig: Lua 5.5 required")

var Timeout = 2 * time.Second

const maxSourceBytes = 8 << 20

var Version = "dev"

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

func Load(path string) (Document, error) {
	path = filepath.Clean(path)
	if path == "" || path == "." {
		return Document{}, errors.New("luaconfig: empty path")
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxSourceBytes {
		return Document{}, fmt.Errorf("%s: configuration is larger than %d bytes", path, maxSourceBytes)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return Document{}, fmt.Errorf("%s: %w", path, err)
	}
	return load(path, src, filepath.Dir(path))
}

func LoadBytes(name string, src []byte) (Document, error) {
	if strings.TrimSpace(name) == "" {
		name = "init.lua"
	}
	return load(name, src, filepath.Dir(name))
}

func load(name string, src []byte, configDir string) (Document, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return Document{}, errors.New("luaconfig: name contains NUL")
	}
	src = bytes.TrimPrefix(src, utf8BOM)
	if len(src) > maxSourceBytes {
		return Document{}, fmt.Errorf("%s: configuration is larger than %d bytes", name, maxSourceBytes)
	}
	interpreter, err := Interpreter()
	if err != nil {
		return Document{}, fmt.Errorf("%s: %w", name, err)
	}
	raw, err := evaluate(interpreter, name, configDir, src)
	if err != nil {
		return Document{}, err
	}
	return decodeDocument(name, raw)
}

func IsLua(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".lua":
		return true
	case ".json":
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	raw = bytes.TrimSpace(bytes.TrimPrefix(raw, utf8BOM))
	if len(raw) == 0 {
		return false
	}
	if json.Valid(raw) {
		return false
	}
	head := raw
	if len(head) > 4096 {
		head = head[:4096]
	}
	lower := bytes.ToLower(head)
	for _, marker := range [][]byte{
		[]byte("return"), []byte("local "), []byte("--"), []byte("dotagents."), []byte("function "),
	} {
		if bytes.HasPrefix(lower, marker) || bytes.Contains(lower, marker) {
			return true
		}
	}
	return bytes.Contains(head, []byte("="))
}
