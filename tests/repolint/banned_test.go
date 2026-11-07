package repolint_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// bannedMiddleDot is the Unicode middle dot. It is banned in this repository:
// brand copy uses commas, spaces or arrows instead.
const (
	bannedMiddleDot = string(rune(0x00b7))
	bannedEscape    = "\\" + "u00b7"
	bannedEscapeCap = "\\" + "U000000b7"
)

// TestNoBannedMiddleDot keeps the ban enforceable. It scans repository text
// files and paths; binary files and generated dependency/vendor trees are
// skipped.
func TestNoBannedMiddleDot(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate repository root")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "bin": true, "dist": true,
		".cache": true, ".idea": true, ".vscode": true,
	}
	var hits []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := entry.Name()
		if entry.IsDir() {
			if skipDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(name, bannedMiddleDot) {
			hits = append(hits, path+": file name contains the banned middle dot")
		}
		if strings.HasSuffix(name, ".test") {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.Size() > 8<<20 {
			return nil //nolint:nilerr // unreadable and oversized files are skipped
		}
		data, err := os.ReadFile(path)
		if err != nil || (!bytes.Contains(data, []byte(bannedMiddleDot)) && !bytes.Contains(data, []byte(bannedEscape)) && !bytes.Contains(data, []byte(bannedEscapeCap))) {
			return nil //nolint:nilerr // unreadable files are skipped
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, bannedMiddleDot) || strings.Contains(line, bannedEscape) || strings.Contains(line, bannedEscapeCap) {
				hits = append(hits, path+":"+itoa(i+1)+": contains the banned middle dot")
				if len(hits) >= 100 {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan repository: %v", err)
	}
	if len(hits) > 0 {
		t.Fatalf("banned U+00B7 middle dot found in %d place(s):\n%s", len(hits), strings.Join(hits, "\n"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
