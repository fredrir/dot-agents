package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Save validates f and atomically writes it to path as indented JSON.
//
// The file is created with mode 0600 and its directory with 0700. Data is written to a
// temporary file in the same directory, synced, and renamed over path, so readers either see
// the previous file or the complete new one. Invalid configuration never reaches disk.
func Save(path string, f File) (err error) {
	if path = filepath.Clean(path); path == "" || path == "." {
		return errors.New("config: save: path is required")
	}
	if err := f.Validate(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("config: encode: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create %s: %w", dir, err)
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("config: create temporary file in %s: %w", dir, err)
	}
	name := temp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(name)
		}
	}()
	if err = temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("config: set mode on %s: %w", name, err)
	}
	if _, err = temp.Write(raw); err != nil {
		_ = temp.Close()
		return fmt.Errorf("config: write %s: %w", name, err)
	}
	if err = temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("config: sync %s: %w", name, err)
	}
	if err = temp.Close(); err != nil {
		return fmt.Errorf("config: close %s: %w", name, err)
	}
	if err = os.Rename(name, path); err != nil {
		return fmt.Errorf("config: replace %s: %w", path, err)
	}
	// Rename durability: a crash after rename but before the directory is synced could lose the
	// entry on some filesystems. Not every platform allows syncing a directory, so only best effort.
	if directory, openErr := os.Open(dir); openErr == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}
