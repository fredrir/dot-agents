//go:build unix

package paths

import (
	"fmt"
	"os"
)

// secureDir tightens an existing state directory to dirMode. MkdirAll only
// applies dirMode to directories it creates, so an existing directory created
// with a wider umask is fixed up here.
func secureDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("stat %s: %w", dir, err)
	}
	if info.Mode().Perm() == dirMode {
		return nil
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return fmt.Errorf("secure %s: %w", dir, err)
	}
	return nil
}
