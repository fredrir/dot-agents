package license_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate repository root")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestLicenseAndNotices(t *testing.T) {
	root := repoRoot(t)
	licenseText, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MIT License", "SPDX-License-Identifier: MIT", "Copyright (c) 2026 fredrir"} {
		if !bytes.Contains(licenseText, []byte(want)) {
			t.Errorf("LICENSE does not contain %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "NOTICE")); err != nil {
		t.Errorf("NOTICE is missing: %v", err)
	}
	notices, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(notices, []byte("NOASSERTION")) {
		t.Error("THIRD_PARTY_NOTICES.md contains an unresolved license identifier")
	}
	if got := bytes.Count(notices, []byte("\n")); got > 2000 {
		t.Errorf("THIRD_PARTY_NOTICES.md has %d lines; keep it under 2000", got)
	}
}

func TestEveryCompiledModuleIsNoticed(t *testing.T) {
	root := repoRoot(t)
	notices, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}

	const format = `{{if not .Standard}}{{with .Module}}{{if not .Main}}{{printf "%s\t%s" .Path .Version}}{{end}}{{end}}{{end}}`
	cmd := exec.Command("go", "list", "-deps", "-f", format, "./cmd/dot-agents")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("go list: %v\n%s", err, exitErr.Stderr)
		}
		t.Fatalf("go list: %v", err)
	}

	seen := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 2 {
			t.Fatalf("unexpected go list line %q", line)
		}
		row := "| `" + parts[0] + "` |"
		if !strings.Contains(string(notices), row) {
			t.Errorf("compiled module missing from THIRD_PARTY_NOTICES.md: %s %s", parts[0], parts[1])
		}
		seen++
	}
	if seen == 0 {
		t.Fatal("go list returned no compiled modules")
	}
}
