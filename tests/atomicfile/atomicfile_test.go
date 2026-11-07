package atomicfile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/atomicfile"
)

func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".*.tmp"))
	require.NoError(t, err)
	return matches
}

func TestWriteFileCreatesParentsAndFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "file.txt")
	require.NoError(t, atomicfile.WriteFile(path, []byte("hello\n")))
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "hello\n", string(saved))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "new files default to 0600")
	require.Empty(t, tempFiles(t, filepath.Dir(path)))
}

func TestWriteFilePreservesExistingMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.txt")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	require.NoError(t, atomicfile.WriteFile(path, []byte("complete new content")))
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "complete new content", string(saved))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteUsesModeForNewFileAndPreservesForExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool.sh")
	require.NoError(t, atomicfile.Write(path, []byte("one"), 0o750))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, fs.FileMode(0o750), info.Mode().Perm())
	require.NoError(t, atomicfile.Write(path, []byte("two"), 0o600))
	info, err = os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, fs.FileMode(0o750), info.Mode().Perm(), "existing mode wins")
}

func TestWriteFileEmptyData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.txt")
	require.NoError(t, atomicfile.WriteFile(path, nil))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Zero(t, info.Size())
}

func TestWriteFileFollowsSymlinkAndPreservesLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
	link := filepath.Join(dir, "link.txt")
	require.NoError(t, os.Symlink("target.txt", link))

	require.NoError(t, atomicfile.WriteFile(link, []byte("new")))

	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&fs.ModeSymlink, "link must remain a symlink")
	saved, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "new", string(saved))
	info, err = os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteFileFollowsSymlinkChain(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	require.NoError(t, os.Symlink("second", first))
	require.NoError(t, os.Symlink("target.txt", second))

	require.NoError(t, atomicfile.WriteFile(first, []byte("new")))

	for _, link := range []string{first, second} {
		info, err := os.Lstat(link)
		require.NoError(t, err)
		require.NotZero(t, info.Mode()&fs.ModeSymlink)
	}
	saved, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "new", string(saved))
}

func TestWriteFileFollowsDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link.txt")
	require.NoError(t, os.Symlink(filepath.Join("missing", "target.txt"), link))

	require.NoError(t, atomicfile.WriteFile(link, []byte("created")))

	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&fs.ModeSymlink)
	saved, err := os.ReadFile(filepath.Join(dir, "missing", "target.txt"))
	require.NoError(t, err)
	require.Equal(t, "created", string(saved))
}

func TestWriteFileRejectsSymlinkLoop(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	require.NoError(t, os.Symlink("second", first))
	require.NoError(t, os.Symlink("first", second))

	err := atomicfile.WriteFile(first, []byte("x"))
	require.ErrorIs(t, err, syscall.ELOOP)
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteFileRejectsReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "locked.txt")
	require.NoError(t, os.WriteFile(path, []byte("keep"), 0o400))

	err := atomicfile.WriteFile(path, []byte("replace"))
	require.ErrorIs(t, err, fs.ErrPermission)
	saved, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	require.Equal(t, "keep", string(saved))
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteFileRejectsReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	require.NoError(t, os.Mkdir(locked, 0o500))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	err := atomicfile.WriteFile(filepath.Join(locked, "file.txt"), []byte("x"))
	require.ErrorIs(t, err, fs.ErrPermission)
	require.Empty(t, tempFiles(t, locked))
}

func TestWriteFileRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	err := atomicfile.WriteFile(dir, []byte("x"))
	require.ErrorIs(t, err, syscall.EISDIR)
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteFileRejectsPathBelowFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o644))

	err := atomicfile.WriteFile(filepath.Join(file, "child"), []byte("x"))
	require.ErrorIs(t, err, syscall.ENOTDIR)
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteFileLargeData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "large.bin")
	data := make([]byte, 4<<20)
	for i := range data {
		data[i] = byte(i % 251)
	}
	require.NoError(t, atomicfile.WriteFile(path, data))
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Len(t, saved, len(data))
	require.Equal(t, data, saved)
	require.Empty(t, tempFiles(t, dir))
}

func TestWriteFileRejectsEmptyPath(t *testing.T) {
	err := atomicfile.WriteFile("", []byte("x"))
	require.Error(t, err)
}

func TestWriteFilePreservesContentsOnFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o400))
	err := atomicfile.WriteFile(path, []byte("replacement"))
	require.True(t, errors.Is(err, fs.ErrPermission))
	saved, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	require.Equal(t, "original", string(saved))
}
