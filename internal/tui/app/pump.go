package app

import (
	"sync"

	tea "charm.land/bubbletea/v2"
)

// pump buffers events from background goroutines without ever blocking them, handing batches to the UI.
type pump[T any] struct {
	mu     sync.Mutex
	items  []T
	signal chan struct{}
	done   chan struct{}
	once   sync.Once
}

func newPump[T any]() *pump[T] {
	return &pump[T]{signal: make(chan struct{}, 1), done: make(chan struct{})}
}

func (p *pump[T]) push(item T) {
	p.mu.Lock()
	p.items = append(p.items, item)
	p.mu.Unlock()
	select {
	case p.signal <- struct{}{}:
	default:
	}
}

func (p *pump[T]) close() { p.once.Do(func() { close(p.done) }) }

func (p *pump[T]) next(wrap func([]T) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-p.signal:
		case <-p.done:
			return nil
		}
		p.mu.Lock()
		items := p.items
		p.items = nil
		p.mu.Unlock()
		return wrap(items)
	}
}
