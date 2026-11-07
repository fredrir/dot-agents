package client

import (
	"testing"
	"time"
)

func fixed(value float64) func() float64 {
	return func() float64 { return value }
}

// TestBackoffDelayGrowsExponentiallyAndCaps pins the reconnect curve. The
// low-jitter sample returns the lower bound (half) of each interval.
func TestBackoffDelayGrowsExponentiallyAndCaps(t *testing.T) {
	want := []time.Duration{
		125 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
		time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second,
	}
	for attempt, delay := range want {
		got := backoffDelay(attempt, retryMin, retryMax, fixed(0))
		if got != delay {
			t.Errorf("attempt %d: got %s, want %s", attempt, got, delay)
		}
	}
}

// TestBackoffDelayStaysWithinJitterBand checks the random sample never leaves
// the interval or exceeds the cap.
func TestBackoffDelayStaysWithinJitterBand(t *testing.T) {
	for attempt := 0; attempt < 12; attempt++ {
		low := backoffDelay(attempt, retryMin, retryMax, fixed(0))
		high := backoffDelay(attempt, retryMin, retryMax, fixed(0.999999))
		if high <= low {
			t.Fatalf("attempt %d: high %s must exceed low %s", attempt, high, low)
		}
		if high > retryMax {
			t.Fatalf("attempt %d: %s exceeds cap %s", attempt, high, retryMax)
		}
	}
}

// TestBackoffDelayHandlesBadInput covers the defensive clamps used by callers
// that may start from a fresh or saturated attempt counter.
func TestBackoffDelayHandlesBadInput(t *testing.T) {
	if got, want := backoffDelay(-5, retryMin, retryMax, fixed(0)), retryMin/2; got != want {
		t.Errorf("negative attempt: got %s, want %s", got, want)
	}
	if got, want := backoffDelay(0, 0, 0, fixed(0)), 500*time.Microsecond; got != want {
		t.Errorf("zero bounds: got %s, want %s", got, want)
	}
	if got := backoffDelay(3, 10*time.Second, time.Second, fixed(1)); got != 10*time.Second {
		t.Errorf("min above max: got %s, want 10s", got)
	}
}

func TestRetryDelayUsesFullJitter(t *testing.T) {
	seen := map[time.Duration]bool{}
	for i := 0; i < 8; i++ {
		delay := retryDelay(0)
		if delay < retryMin/2 || delay >= retryMin {
			t.Fatalf("delay %s outside [%s, %s)", delay, retryMin/2, retryMin)
		}
		seen[delay] = true
	}
	if len(seen) == 1 {
		t.Error("retryDelay never jittered")
	}
}
