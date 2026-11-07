package luaconfig

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed harness.lua
var harnessSource string

const (
	maxStdoutBytes = 16 << 20
	maxStderrBytes = 64 << 10
)

// evaluate runs one Lua 5.5 process. It returns the JSON document written by the
// harness, or an error whose text already carries the Lua chunk name and line.
func evaluate(interpreter, name, configDir string, src []byte) ([]byte, error) {
	timeout := Timeout
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	configDir = filepath.Clean(configDir)
	if configDir == "" {
		configDir = "."
	}
	metadata := map[string]string{
		"DOT_AGENTS_LUACONFIG_NAME":       name,
		"DOT_AGENTS_LUACONFIG_CONFIG_DIR": configDir,
		"DOT_AGENTS_LUACONFIG_HOME":       home,
		"DOT_AGENTS_LUACONFIG_CWD":        cwd,
		"DOT_AGENTS_LUACONFIG_VERSION":    Version,
	}
	for key, value := range metadata {
		if strings.IndexByte(value, 0) >= 0 {
			return nil, fmt.Errorf("%s: %s contains NUL", name, key)
		}
	}

	// The harness starts with a comment. Lua 5.5 treats an argument beginning
	// with "-" after -e as another option, so leading whitespace keeps the
	// chunk argument unambiguous.
	cmd := exec.CommandContext(ctx, interpreter, "-E", "-e", "\n"+harnessSource)
	cmd.Env = environment(metadata)
	cmd.Stdin = bytes.NewReader(src)
	stdout := &cappedBuffer{limit: maxStdoutBytes}
	stderr := &cappedBuffer{limit: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 250 * time.Millisecond

	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s: evaluation timed out after %s", name, timeout)
	}
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		if stderr.truncated {
			message += "\n(stderr truncated)"
		}
		return nil, errors.New(withName(name, message))
	}
	if stdout.truncated {
		return nil, fmt.Errorf("%s: Lua output exceeds %d bytes", name, maxStdoutBytes)
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("%s: Lua produced no configuration output", name)
	}
	return stdout.Bytes(), nil
}

// withName prefixes diagnostics that do not already carry the chunk name. Lua
// compile/runtime errors start with "name:line:"; harness conversion errors
// start with a table path such as "providers.ntnu.models[0].id:".
func withName(name, message string) string {
	if strings.HasPrefix(message, name+":") || strings.HasPrefix(message, name+" ") {
		return message
	}
	return name + ": " + message
}

// environment copies the parent environment and replaces the metadata keys so a
// stale value inherited from a parent process cannot win.
func environment(overrides map[string]string) []string {
	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[key]; replaced {
			continue
		}
		env = append(env, entry)
	}
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}
	return env
}

// cappedBuffer stores at most limit bytes and reports whether it truncated.
// It never blocks or errors the child; excess output is drained and discarded.
type cappedBuffer struct {
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(data []byte) (int, error) {
	remaining := b.limit - b.buffer.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(data), nil
	}
	if len(data) > remaining {
		b.truncated = true
		_, _ = b.buffer.Write(data[:remaining])
		return len(data), nil
	}
	_, _ = b.buffer.Write(data)
	return len(data), nil
}

func (b *cappedBuffer) String() string { return b.buffer.String() }

func (b *cappedBuffer) Len() int { return b.buffer.Len() }

func (b *cappedBuffer) Bytes() []byte { return b.buffer.Bytes() }
