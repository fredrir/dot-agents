package bus_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/bus"
)

func TestDeliversInOrder(t *testing.T) {
	b := bus.New[int](8)
	sub := b.Subscribe(nil)
	defer sub.Close()
	b.Publish(1)
	b.Publish(2)
	for _, want := range []int{1, 2} {
		got, err := sub.Next(context.Background())
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestFilterSkipsEvents(t *testing.T) {
	b := bus.New[int](8)
	sub := b.Subscribe(func(n int) bool { return n%2 == 0 })
	defer sub.Close()
	b.Publish(1)
	b.Publish(2)
	got, err := sub.Next(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, got)
}

func TestOverflowReportsLagThenResumes(t *testing.T) {
	b := bus.New[int](2)
	sub := b.Subscribe(nil)
	defer sub.Close()
	for n := range 5 {
		b.Publish(n)
	}
	_, err := sub.Next(context.Background())
	require.ErrorIs(t, err, bus.ErrLagged)
	b.Publish(42)
	got, err := sub.Next(context.Background())
	require.NoError(t, err)
	require.Equal(t, 42, got)
}

func TestPublishNeverBlocksOnSlowSubscriber(t *testing.T) {
	b := bus.New[int](1)
	slow := b.Subscribe(nil)
	defer slow.Close()
	done := make(chan struct{})
	go func() {
		for n := range 10_000 {
			b.Publish(n)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked on a subscriber that never reads")
	}
}

func TestCloseEndsWaiters(t *testing.T) {
	b := bus.New[int](2)
	sub := b.Subscribe(nil)
	errs := make(chan error, 1)
	go func() {
		_, err := sub.Next(context.Background())
		errs <- err
	}()
	b.Close()
	require.ErrorIs(t, <-errs, bus.ErrClosed)
}

func TestNextHonorsContext(t *testing.T) {
	sub := bus.New[int](2).Subscribe(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := sub.Next(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
