package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

const dirMode = 0o700

type Layout struct {
	Home string
}

func Default() (Layout, error) {
	agentDir := os.Getenv("PI_CODING_AGENT_DIR")
	if agentDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Layout{}, fmt.Errorf("resolve home directory: %w", err)
		}
		agentDir = filepath.Join(home, ".pi", "agent")
	}
	return Layout{Home: filepath.Join(agentDir, "dot-agents")}, nil
}

func (l Layout) Database() string { return filepath.Join(l.Home, "state.db") }

func (l Layout) Sessions(team string) string { return filepath.Join(l.Home, "sessions", team) }

func (l Layout) Spill(team string) string { return filepath.Join(l.Home, "spill", team) }

func (l Layout) Receipts(team string) string { return filepath.Join(l.Home, "receipts", team) }

func (l Layout) Logs() string { return filepath.Join(l.Home, "logs") }

// Socket paths stay short because macOS limits unix socket paths to 104 bytes.
func (l Layout) Socket(team string) string {
	digest := sha256.Sum256([]byte(team))
	return filepath.Join(l.Home, "run", hex.EncodeToString(digest[:6])+".sock")
}

func Ensure(dirs ...string) error {
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, dirMode); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("stat %s: %w", dir, err)
		}
		if info.Mode().Perm() == dirMode {
			continue
		}
		// MkdirAll leaves an existing directory's mode alone. Tighten it so
		// state, sessions and logs are never group/world readable.
		if err := os.Chmod(dir, dirMode); err != nil {
			return fmt.Errorf("secure %s: %w", dir, err)
		}
	}
	return nil
}
