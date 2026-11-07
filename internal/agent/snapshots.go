package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	maxSnapshotFileBytes = 1 << 20
	maxSnapshotTotalBytes = 8 << 20
	maxSnapshots = 100
)

type Checkpoint struct {
	Index        int
	CallID       string
	Tool         string
	Path         string
	At           time.Time
	Unreversible bool
	MessageIndex int
	Detail       string
}

type fileSnapshot struct {
	path    string
	existed bool
	content []byte
	mode    fs.FileMode
}

type checkpoint struct {
	Checkpoint
	snapshot *fileSnapshot
}

func (a *Agent) snapshot(call llm.Part) {
	switch call.Name {
	case "edit", "write", "bash":
	default:
		return
	}
	cp := checkpoint{Checkpoint: Checkpoint{CallID: call.ID, Tool: call.Name, At: time.Now()}}
	a.mu.Lock()
	cp.MessageIndex = a.messageIndexLocked(call.ID)
	a.mu.Unlock()
	switch call.Name {
	case "bash":
		cp.Unreversible = true
		cp.Detail = bashCommand(call.Arguments)
	case "edit", "write":
		path, err := callPath(call.Arguments)
		switch {
		case err != nil || path == "":
			cp.Unreversible = true
			cp.Detail = "could not determine the affected file"
		default:
			cp.Path = a.resolve(path)
			snapshot, note := captureFile(cp.Path)
			if note != "" {
				cp.Unreversible = true
				cp.Detail = note
			} else {
				cp.snapshot = snapshot
			}
		}
	}
	a.addCheckpoint(cp)
}

func (a *Agent) Checkpoints() []Checkpoint {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Checkpoint, len(a.checkpoints))
	for i := range a.checkpoints {
		out[i] = a.checkpoints[i].Checkpoint
	}
	return out
}

func (a *Agent) addCheckpoint(cp checkpoint) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cp.snapshot != nil {
		content := len(cp.snapshot.content)
		if a.snapshotCount >= maxSnapshots || a.snapshotBytes+content > maxSnapshotTotalBytes {
			cp.snapshot = nil
			cp.Unreversible = true
			if cp.Detail == "" {
				cp.Detail = "checkpoint memory limit reached; changes cannot be undone"
			}
		} else {
			a.snapshotCount++
			a.snapshotBytes += content
		}
	}
	cp.Index = len(a.checkpoints)
	a.checkpoints = append(a.checkpoints, cp)
}

func (a *Agent) recountSnapshotsLocked() {
	a.snapshotCount, a.snapshotBytes = 0, 0
	for _, cp := range a.checkpoints {
		if cp.snapshot != nil {
			a.snapshotCount++
			a.snapshotBytes += len(cp.snapshot.content)
		}
	}
}

func (a *Agent) messageIndexLocked(callID string) int {
	if callID != "" {
		for i, message := range a.messages {
			for _, part := range message.Parts {
				if part.Kind == llm.PartToolCall && part.ID == callID {
					return i
				}
			}
		}
	}
	return len(a.messages)
}

func captureFile(path string) (*fileSnapshot, string) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &fileSnapshot{path: path}, ""
	case err != nil:
		return nil, "cannot snapshot " + path + ": " + err.Error()
	case info.IsDir():
		return nil, "cannot snapshot directory " + path
	case !info.Mode().IsRegular():
		return nil, fmt.Sprintf("cannot snapshot %s: not a regular file (%s); changes cannot be undone",
			path, snapshotFileKind(info.Mode()))
	case info.Size() > maxSnapshotFileBytes:
		return nil, fmt.Sprintf("file too large to snapshot (%d bytes); changes cannot be undone", info.Size())
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "cannot snapshot " + path + ": " + err.Error()
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil {
		return nil, "cannot snapshot " + path + ": " + err.Error()
	}
	if !opened.Mode().IsRegular() {
		return nil, fmt.Sprintf("cannot snapshot %s: not a regular file (%s); changes cannot be undone",
			path, snapshotFileKind(opened.Mode()))
	}
	if opened.Size() > maxSnapshotFileBytes {
		return nil, fmt.Sprintf("file too large to snapshot (%d bytes); changes cannot be undone", opened.Size())
	}
	content, err := io.ReadAll(io.LimitReader(file, maxSnapshotFileBytes+1))
	if err != nil {
		return nil, "cannot snapshot " + path + ": " + err.Error()
	}
	if len(content) > maxSnapshotFileBytes {
		return nil, fmt.Sprintf("file too large to snapshot (%d bytes); changes cannot be undone", len(content))
	}
	return &fileSnapshot{path: path, existed: true, content: content, mode: opened.Mode()}, ""
}

func snapshotFileKind(mode fs.FileMode) string {
	switch {
	case mode.IsDir():
		return "directory"
	case mode&fs.ModeNamedPipe != 0:
		return "named pipe"
	case mode&fs.ModeSocket != 0:
		return "socket"
	case mode&fs.ModeDevice != 0 && mode&fs.ModeCharDevice != 0:
		return "character device"
	case mode&fs.ModeDevice != 0:
		return "block device"
	case mode&fs.ModeIrregular != 0:
		return "irregular file"
	default:
		return "not a regular file"
	}
}

func (a *Agent) resolve(path string) string {
	switch {
	case path == "":
		path = "."
	case path == "~":
		path = homeDir()
	case strings.HasPrefix(path, "~/"):
		path = filepath.Join(homeDir(), path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.cwd, path)
	}
	return filepath.Clean(path)
}

func homeDir() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "~"
	}
	return dir
}

func bashCommand(raw string) string {
	var args struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(raw), &args) != nil {
		return ""
	}
	return strings.TrimSpace(args.Command)
}

func callPath(raw string) (string, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return "", err
	}
	return strings.TrimSpace(args.Path), nil
}
