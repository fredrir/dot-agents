package luaconfig

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// envInterpreter lets users pin the interpreter. When set, no fallback is tried.
const envInterpreter = "DOT_AGENTS_LUA"

var lua55Pattern = regexp.MustCompile(`(?m)\bLua 5\.5(?:\.\d+)?\b`)

var interpreterCandidates = []string{"lua5.5", "lua5.5.1", "lua5.5.0", "lua55", "lua"}

// Interpreter returns the Lua 5.5 executable Load will use.
//
// The search order is lua5.5, lua5.5.1, lua5.5.0, lua55 and lua on PATH. Each
// candidate must report Lua 5.5.x from -v. DOT_AGENTS_LUA overrides the search
// and is validated the same way; when it is set, no fallback is attempted.
func Interpreter() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return discover(ctx)
}

func discover(ctx context.Context) (string, error) {
	if override := strings.TrimSpace(os.Getenv(envInterpreter)); override != "" {
		path, err := exec.LookPath(override)
		if err != nil {
			return "", fmt.Errorf("%w: %s=%q: %v", ErrNoInterpreter, envInterpreter, override, err)
		}
		if _, err := interpreterVersion(ctx, path); err != nil {
			return "", fmt.Errorf("%w: %s: %v", ErrInterpreterVersion, path, err)
		}
		return path, nil
	}
	var tried []string
	found := false
	for _, name := range interpreterCandidates {
		path, err := exec.LookPath(name)
		if err != nil {
			tried = append(tried, name+" (not found)")
			continue
		}
		found = true
		if _, err := interpreterVersion(ctx, path); err != nil {
			tried = append(tried, fmt.Sprintf("%s (%v)", name, err))
			continue
		}
		return path, nil
	}
	target := ErrNoInterpreter
	if found {
		target = ErrInterpreterVersion
	}
	return "", fmt.Errorf("%w: install Lua 5.5 or set %s (tried %s)",
		target, envInterpreter, strings.Join(tried, ", "))
}

// interpreterVersion runs path -v and returns the matching "Lua 5.5[.patch]"
// banner. An error means the executable is unusable or is not Lua 5.5.
func interpreterVersion(ctx context.Context, path string) (string, error) {
	cmd := exec.CommandContext(ctx, path, "-E", "-v")
	cmd.WaitDelay = 250 * time.Millisecond
	stdout := &cappedBuffer{limit: maxStderrBytes}
	stderr := &cappedBuffer{limit: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("version check timed out")
	}
	// Lua prints -v on stderr, but some builds or wrappers use stdout.
	out := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
	if err != nil {
		if out == "" {
			out = err.Error()
		}
		return "", fmt.Errorf("run -v: %s", out)
	}
	match := lua55Pattern.FindString(out)
	if match == "" {
		if out == "" {
			out = "no version output"
		}
		return "", fmt.Errorf("reports %q, want Lua 5.5", out)
	}
	return match, nil
}
