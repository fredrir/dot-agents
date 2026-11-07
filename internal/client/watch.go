package client

import (
	"context"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/fredrir/dot-agents/internal/agent"
	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
)

type opener func(ctx context.Context) (*connect.ServerStreamForClient[v1.SubscribeResponse], error)

// watch keeps one subscription open and turns every inbox event into a wakeup; each (re)subscribe also wakes.
type watch struct {
	once   sync.Once
	signal chan struct{}

	mu  sync.Mutex
	err error
}

func newWatch() *watch { return &watch{signal: make(chan struct{}, 1)} }

func (w *watch) wait(ctx context.Context, open opener) error {
	w.once.Do(func() { go w.run(ctx, open) })
	if err := w.terminal(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.signal:
		return w.terminal()
	}
}

func (w *watch) terminal() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

func (w *watch) notify() {
	select {
	case w.signal <- struct{}{}:
	default:
	}
}

func (w *watch) stop(err error) {
	w.mu.Lock()
	w.err = err
	w.mu.Unlock()
	w.notify()
}

func (w *watch) run(ctx context.Context, open opener) {
	unavailable := 0
	for ctx.Err() == nil {
		stream, err := open(ctx)
		if err == nil {
			for stream.Receive() {
				// A delivered event proves the subscription works; the next
				// failure starts a fresh backoff.
				unavailable = 0
				w.notify()
			}
			err = stream.Err()
			_ = stream.Close()
		}
		if ctx.Err() != nil {
			return
		}
		switch connect.CodeOf(err) {
		case connect.CodeFailedPrecondition:
			w.stop(wrap(err))
			return
		case connect.CodeUnavailable:
			unavailable++
			if unavailable >= maxUnavailable {
				w.stop(fmt.Errorf("%w: kernel unreachable", agent.ErrLost))
				return
			}
		default:
			unavailable = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay(unavailable)):
		}
	}
}
