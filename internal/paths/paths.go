package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// dirMode is the Unix mode for state directories. Windows ignores per-mode
// bits on directories: the mode is inherited from the parent ACL, and
// [Ensure] only creates the directory there.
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

// Socket is the kernel's AF_UNIX socket path. The name is a short hash because
// unix socket paths are size limited: 104 bytes on macOS, 108 on Linux and
// Windows (Windows 10 1803+ supports AF_UNIX; the socket lives in the kernel's
// socket namespace rather than on disk). Both the listener and the dialer use
// this one function, so the address always matches.
//
// When Home is so deep that the state socket would exceed the platform limit,
// the socket moves to a short per-user directory under os.TempDir(). The name
// there hashes Home and team together, so two layouts never share a socket.
func (l Layout) Socket(team string) string {
	digest := sha256.Sum256([]byte(team))
	path := filepath.Join(l.Home, "run", hex.EncodeToString(digest[:6])+".sock")
	if len(path) <= socketPathLimit() {
		return path
	}
	sum := sha256.Sum256([]byte(l.Home + "\x00" + team))
	dir := filepath.Join(os.TempDir(), "dot-agents-"+socketOwner())
	// Ensure makes the directory 0700 before anything binds in it. api.Listen
	// repeats this when it creates the listener, so a failure here (a read-only
	// temp dir, for example) surfaces with a useful error from there instead of
	// being silently ignored.
	_ = Ensure(dir)
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".sock")
}

// socketPathLimit is the longest sun_path the platform accepts, including the
// terminating NUL that bind accounts for. macOS and the BSDs are the strictest
// at 104 bytes; Linux and Windows allow 108.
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
		// MkdirAll leaves an existing directory's mode alone. Tighten it so
		// state, sessions and logs are never group/world readable.
		if err := secureDir(dir); err != nil {
			return err
		}
	}
	return nil
}
