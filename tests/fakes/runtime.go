// Package fakes provides an in-memory runtime for kernel and API tests.
package fakes

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/runtime"
)

type Runtime struct {
	Started chan *Process
}

func NewRuntime() *Runtime {
	return &Runtime{Started: make(chan *Process, 32)}
}

func (f *Runtime) Start(_ context.Context, spec runtime.Spec) (runtime.Process, error) {
	process := &Process{Spec: spec, mode: spec.Mode, events: make(chan runtime.Event, 64), answers: make(chan DialogAnswer, 8)}
	f.Started <- process
	return process, nil
}

func (f *Runtime) Next(t *testing.T) *Process {
	t.Helper()
	select {
	case process := <-f.Started:
		return process
	case <-time.After(5 * time.Second):
		t.Fatal("no process started")
		return nil
	}
}

type Process struct {
	Spec    runtime.Spec
	events  chan runtime.Event
	answers chan DialogAnswer
	once    sync.Once
	mu      sync.Mutex
	aborted bool
	stopped bool
	mode    string
	modes   []string
}

type DialogAnswer struct {
	RequestID string
	Answer    runtime.Answer
}

func (p *Process) Events() <-chan runtime.Event { return p.events }

func (p *Process) Abort() error {
	p.mu.Lock()
	p.aborted = true
	p.mu.Unlock()
	return nil
}

func (p *Process) SetMode(mode string) error {
	p.mu.Lock()
	p.mode = mode
	p.modes = append(p.modes, mode)
	p.mu.Unlock()
	return nil
}

func (p *Process) Mode() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode
}

// Modes reports every live mode command in order, so tests can assert that the
// kernel propagated a change to an existing child.
func (p *Process) Modes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.modes...)
}

func (p *Process) WasAborted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.aborted
}

func (p *Process) AnswerDialog(requestID string, answer runtime.Answer) error {
	p.answers <- DialogAnswer{RequestID: requestID, Answer: answer}
	return nil
}

func (p *Process) Answer(t *testing.T) DialogAnswer {
	t.Helper()
	select {
	case answer := <-p.answers:
		return answer
	case <-time.After(5 * time.Second):
		t.Fatal("no dialog answer delivered")
		return DialogAnswer{}
	}
}

func (p *Process) Stop(context.Context) error {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	p.Exit()
	return nil
}

func (p *Process) WasStopped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

func (p *Process) Exit() {
	p.once.Do(func() {
		p.events <- runtime.Event{Kind: runtime.EventExited}
		close(p.events)
	})
}

// Crash exits the process with an error and stderr, the way a failed child
// reports why it died.
func (p *Process) Crash(err error, stderr string) {
	p.once.Do(func() {
		p.events <- runtime.Event{Kind: runtime.EventExited, Err: err, Stderr: stderr}
		close(p.events)
	})
}

func (p *Process) Emit(events ...runtime.Event) {
	for _, event := range events {
		p.events <- event
	}
}

func (p *Process) Finish(text string) {
	p.Emit(
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{Kind: runtime.EventAssistant, Text: text, StopReason: "stop"},
		runtime.Event{Kind: runtime.EventSettled},
	)
}

func (p *Process) Env(key string) string {
	for _, entry := range p.Spec.Env {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value
		}
	}
	return ""
}

func (p *Process) Responder(t *testing.T) kernel.Caller {
	t.Helper()
	dialog, err := strconv.ParseInt(p.Env(kernel.EnvDialog), 10, 64)
	require.NoError(t, err)
	epoch, err := strconv.ParseInt(p.Env(kernel.EnvEpoch), 10, 64)
	require.NoError(t, err)
	return kernel.Caller{AgentID: p.Env(kernel.EnvAgent), DialogID: dialog, Epoch: epoch}
}

func (p *Process) Caller(t *testing.T) kernel.Caller {
	t.Helper()
	epoch, err := strconv.ParseInt(p.Env(kernel.EnvEpoch), 10, 64)
	require.NoError(t, err)
	return kernel.Caller{AgentID: p.Env(kernel.EnvAgent), Epoch: epoch}
}
