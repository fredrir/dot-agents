package atomicfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const DefaultMode fs.FileMode = 0o600

func WriteFile(path string, data []byte) error {
	return Write(path, data, DefaultMode)
}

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
	syncDir(dir)
	return nil
}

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
