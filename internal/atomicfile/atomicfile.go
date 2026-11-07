// Package atomicfile writes files so a crash or full disk leaves either the
// previous contents or the complete new contents, never a truncated file.
//
// Data is written to a temporary file in the destination directory, synced,
// and renamed over the destination. The temporary file is removed if any step
// fails.
//
// Symbolic links are followed: the link itself is preserved and its final
// target is replaced atomically. Relative link targets are resolved against
// the directory containing the link. A dangling link is left in place and its
// target is created, matching os.WriteFile. Note that replacing the target
// breaks hard links to it, since the replacement has a new inode.
//
// On Windows the mode bits only control the read-only attribute: a new file
// inherits its ACL from the destination directory, so 0600/0644 are advisory
// there. The replacement itself is still atomic (MoveFileEx with
// MOVEFILE_REPLACE_EXISTING).
package atomicfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// DefaultMode is used by WriteFile for files that do not exist yet. It is 0600
// rather than 0644: atomicfile backs agent-written files (tool write/edit), and
// those may contain prompts or secrets. Callers that write world-readable files
// pass an explicit mode to [Write].
const DefaultMode fs.FileMode = 0o600

// WriteFile atomically writes data to path, creating missing parent
// directories with mode 0755. An existing file keeps its permission bits; new
// files are created with DefaultMode.
func WriteFile(path string, data []byte) error {
	return Write(path, data, DefaultMode)
}

// Write atomically writes data to path. An existing file keeps its permission
// bits; otherwise mode is used. Missing parent directories are created with
// mode 0755. A read-only existing file is rejected with fs.ErrPermission
// instead of being silently replaced.
func Write(path string, data []byte, mode fs.FileMode) (err error) {
	if path == "" {
		return errors.New("atomicfile: empty path")
	}
	target, err := resolve(filepath.Clean(path))
	if err != nil {
		return err
	}
	mode, err = destinationMode(target, mode)
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("atomicfile: create directory %s: %w", dir, err)
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".*.tmp")
	if err != nil {
		return fmt.Errorf("atomicfile: create temporary file in %s: %w", dir, err)
	}
	name := temp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(name)
		}
	}()
	closeTemp := func(step string, cause error) error {
		_ = temp.Close()
		return fmt.Errorf("atomicfile: %s %s: %w", step, name, cause)
	}
	if err := temp.Chmod(mode.Perm()); err != nil {
		return closeTemp("chmod", err)
	}
	if _, err := temp.Write(data); err != nil {
		return closeTemp("write", err)
	}
	if err := temp.Sync(); err != nil {
		return closeTemp("sync", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("atomicfile: close %s: %w", name, err)
	}
	if err := os.Rename(name, target); err != nil {
		return fmt.Errorf("atomicfile: replace %s: %w", target, err)
	}
	committed = true
	// A crash after rename but before this sync can lose the directory entry
	// on some filesystems. Syncing a directory is not supported everywhere, so
	// it is best effort.
	syncDir(dir)
	return nil
}

// resolve follows symbolic links to their final target, allowing the target
// to be missing. The returned path may be relative if path is relative.
func resolve(path string) (string, error) {
	for range 255 {
		info, err := os.Lstat(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return path, nil
			}
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return path, nil
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = filepath.Clean(target)
	}
	return "", &fs.PathError{Op: "resolve", Path: path, Err: syscall.ELOOP}
}

// destinationMode validates an existing destination and returns the mode the
// replacement should get.
func destinationMode(path string, mode fs.FileMode) (fs.FileMode, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return mode, nil
	case err != nil:
		return 0, err
	case info.IsDir():
		return 0, &fs.PathError{Op: "write", Path: path, Err: syscall.EISDIR}
	case !info.Mode().IsRegular():
		return 0, fmt.Errorf("atomicfile: %s: not a regular file", path)
	}
	// Atomic replacement only needs write permission on the directory, but
	// os.WriteFile also checks the file itself. Opening without truncating
	// preserves that behavior and yields a clear permission error for
	// read-only files.
	check, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return 0, err
	}
	if err := check.Close(); err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

func syncDir(dir string) {
	directory, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = directory.Sync()
	_ = directory.Close()
}
