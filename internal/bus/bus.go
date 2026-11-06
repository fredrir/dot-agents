package bus

import (
	"context"
	"errors"
	"sync"
)

var (
	ErrLagged = errors.New("bus: subscriber lagged; resync from a snapshot")
	ErrClosed = errors.New("bus: subscription closed")
)

type Bus[E any] struct {
	mu       sync.Mutex
	capacity int
	subs     map[*Subscription[E]]struct{}
}

type Subscription[E any] struct {
	bus    *Bus[E]
	filter func(E) bool
	signal chan struct{}

	mu     sync.Mutex
	queue  []E
	lagged bool
	closed bool
}

func New[E any](capacity int) *Bus[E] {
	return &Bus[E]{capacity: max(capacity, 1), subs: map[*Subscription[E]]struct{}{}}
}

func (b *Bus[E]) Subscribe(filter func(E) bool) *Subscription[E] {
	sub := &Subscription[E]{bus: b, filter: filter, signal: make(chan struct{}, 1)}
	b.mu.Lock()
	b.subs[sub] = struct{}{}
	b.mu.Unlock()
	return sub
}

func (b *Bus[E]) Publish(event E) {
	b.mu.Lock()
	subs := make([]*Subscription[E], 0, len(b.subs))
	for sub := range b.subs {
		subs = append(subs, sub)
	}
	b.mu.Unlock()
	for _, sub := range subs {
		if sub.filter == nil || sub.filter(event) {
			sub.push(event)
		}
	}
}

func (b *Bus[E]) Close() {
	b.mu.Lock()
	subs := b.subs
	b.subs = map[*Subscription[E]]struct{}{}
	b.mu.Unlock()
	for sub := range subs {
		sub.close()
	}
}

func (s *Subscription[E]) push(event E) {
	s.mu.Lock()
	switch {
	case s.closed, s.lagged:
	case len(s.queue) >= s.bus.capacity:
		s.queue = s.queue[:0]
		s.lagged = true
	default:
		s.queue = append(s.queue, event)
	}
	s.mu.Unlock()
	s.wake()
}

func (s *Subscription[E]) wake() {
	select {
	case s.signal <- struct{}{}:
	default:
	}
}

func (s *Subscription[E]) Next(ctx context.Context) (E, error) {
	var zero E
	for {
		s.mu.Lock()
		switch {
		case s.lagged:
			s.lagged = false
			s.mu.Unlock()
			return zero, ErrLagged
		case len(s.queue) > 0:
			event := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			return event, nil
		case s.closed:
			s.mu.Unlock()
			return zero, ErrClosed
		}
		s.mu.Unlock()
		select {
		case <-s.signal:
		case <-ctx.Done():
			return zero, ctx.Err()
		}
	}
}

func (s *Subscription[E]) Close() {
	s.bus.mu.Lock()
	delete(s.bus.subs, s)
	s.bus.mu.Unlock()
	s.close()
}

func (s *Subscription[E]) close() {
	s.mu.Lock()
	s.closed = true
	s.queue = nil
	s.mu.Unlock()
	s.wake()
}
