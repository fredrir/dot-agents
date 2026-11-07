package subprocess

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	stdoutBuffer = 1 << 20
	stderrTail   = 4000
	killGrace    = 3 * time.Second
)

type Proc struct {
	cmd *exec.Cmd

	writeMu sync.Mutex
	stdin   io.WriteCloser

	stderrMu sync.Mutex
	stderr   []byte

	exited  chan struct{}
	waitErr error
}

func Start(cmd *exec.Cmd, onLine func([]byte)) (*Proc, error) {
	configureCommand(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	p := &Proc{cmd: cmd, stdin: stdin, exited: make(chan struct{})}
	var readers sync.WaitGroup
	readers.Go(func() { readLines(stdout, onLine) })
	readers.Go(func() { p.readStderr(stderr) })
	go func() {
		readers.Wait()
		p.waitErr = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

func (p *Proc) Exited() <-chan struct{} { return p.exited }

func (p *Proc) Result() (string, error) {
	p.stderrMu.Lock()
	defer p.stderrMu.Unlock()
	return strings.TrimSpace(string(p.stderr)), p.waitErr
}

func (p *Proc) Send(record any) error {
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode record: %w", err)
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	return nil
}

func (p *Proc) Stop(ctx context.Context) error {
	p.writeMu.Lock()
	closeErr := p.stdin.Close()
	p.writeMu.Unlock()
	select {
	case <-p.exited:
		return nil
	case <-ctx.Done():
	}
	p.terminate(false)
	select {
	case <-p.exited:
	case <-time.After(killGrace):
		p.terminate(true)
		<-p.exited
	}
	if closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
		return fmt.Errorf("close stdin: %w", closeErr)
	}
	return nil
}

func (p *Proc) readStderr(stderr io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := stderr.Read(buf)
		if n > 0 {
			p.stderrMu.Lock()
			p.stderr = append(p.stderr, buf[:n]...)
			if len(p.stderr) > stderrTail {
				p.stderr = p.stderr[len(p.stderr)-stderrTail:]
			}
			p.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func readLines(stdout io.Reader, onLine func([]byte)) {
	reader := bufio.NewReaderSize(stdout, stdoutBuffer)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimRight(line, "\r\n"); len(trimmed) > 0 {
			onLine(trimmed)
		}
		if err != nil {
			return
		}
	}
}
