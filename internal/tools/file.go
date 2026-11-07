package tools

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
)

var errNotRegular = errors.New("not a regular file")

type nonRegularError struct {
	kind string
}

func (e *nonRegularError) Error() string { return "not a regular file (" + e.kind + ")" }

func (e *nonRegularError) Unwrap() error { return errNotRegular }

type fileTooLargeError struct {
	size int64
	max  int64
}

func (e *fileTooLargeError) Error() string {
	return fmt.Sprintf("file is %d bytes; limit is %d bytes", e.size, e.max)
}

func regularFile(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &nonRegularError{kind: fileKind(info.Mode())}
	}
	return info, nil
}

func openRegular(path string) (*os.File, os.FileInfo, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, &nonRegularError{kind: fileKind(info.Mode())}
	}
	return file, info, nil
}

func readRegularFile(path string, max int64) ([]byte, error) {
	info, err := regularFile(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > max {
		return nil, &fileTooLargeError{size: info.Size(), max: max}
	}
	file, opened, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if opened.Size() > max {
		return nil, &fileTooLargeError{size: opened.Size(), max: max}
	}
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, &fileTooLargeError{size: int64(len(data)), max: max}
	}
	return data, nil
}

func fileKind(mode fs.FileMode) string {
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
