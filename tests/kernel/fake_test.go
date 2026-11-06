package kernel_test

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

type fakeRuntime struct {
	started chan *fakeProcess
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{started: make(chan *fakeProcess, 32)}
}

func (f *fakeRuntime) Start(_ context.Context, spec runtime.Spec) (runtime.Process, error) {
	process := &fakeProcess{spec: spec, events: make(chan runtime.Event, 64)}
	f.started <- process
	return process, nil
}

func (f *fakeRuntime) next(t *testing.T) *fakeProcess {
	t.Helper()
	select {
	case process := <-f.started:
		return process
	case <-time.After(5 * time.Second):
		t.Fatal("no process started")
		return nil
	}
}

type fakeProcess struct {
	spec    runtime.Spec
	events  chan runtime.Event
	once    sync.Once
	mu      sync.Mutex
	aborted bool
}

func (p *fakeProcess) Events() <-chan runtime.Event { return p.events }

func (p *fakeProcess) Abort() error {
	p.mu.Lock()
	p.aborted = true
	p.mu.Unlock()
	return nil
}

func (p *fakeProcess) wasAborted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.aborted
}

func (p *fakeProcess) Stop(context.Context) error {
	p.exit()
	return nil
}

func (p *fakeProcess) exit() {
	p.once.Do(func() {
		p.events <- runtime.Event{Kind: runtime.EventExited}
		close(p.events)
	})
}

func (p *fakeProcess) emit(events ...runtime.Event) {
	for _, event := range events {
		p.events <- event
	}
}

func (p *fakeProcess) finish(text string) {
	p.emit(
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{Kind: runtime.EventAssistant, Text: text, StopReason: "stop"},
		runtime.Event{Kind: runtime.EventSettled},
	)
}

func (p *fakeProcess) env(key string) string {
	for _, entry := range p.spec.Env {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value
		}
	}
	return ""
}

func (p *fakeProcess) caller(t *testing.T) kernel.Caller {
	t.Helper()
	epoch, err := strconv.ParseInt(p.env(kernel.EnvEpoch), 10, 64)
	require.NoError(t, err)
	return kernel.Caller{AgentID: p.env(kernel.EnvAgent), Epoch: epoch}
}
