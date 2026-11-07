package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

func (l Layout) Socket(team string) string {
	digest := sha256.Sum256([]byte(team))
	path := filepath.Join(l.Home, "run", hex.EncodeToString(digest[:6])+".sock")
	if len(path) <= socketPathLimit() {
		return path
	}
	sum := sha256.Sum256([]byte(l.Home + "\x00" + team))
	dir := filepath.Join(os.TempDir(), "dot-agents-"+socketOwner())
	_ = Ensure(dir)
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".sock")
}

func socketPathLimit() int {
	switch runtime.GOOS {
	case "linux", "android", "windows":
		return 108
	default:
		return 104
	}
}

func Ensure(dirs ...string) error {
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, dirMode); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		if err := secureDir(dir); err != nil {
			return err
		}
	}
	return nil
}
