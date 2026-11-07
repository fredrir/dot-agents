package client

import (
	"math/rand/v2"
	"time"
)

const (
	// retryMin is the first reconnect delay. It is short so a kernel that is
	// still starting up is picked up quickly.
	retryMin = 250 * time.Millisecond
	// retryMax caps the exponential growth of reconnect delays.
	retryMax = 10 * time.Second
	// maxUnavailable is how many consecutive connection failures a member
	// tolerates before it decides the kernel is gone. With the delays below a
	// transient restart of several seconds still reconnects.
	maxUnavailable = 5
)

// backoffDelay returns the delay before the given reconnect attempt, using
// exponential growth capped at max with "full jitter": a random point in the
// upper half of the interval, so many agents do not reconnect in lockstep.
// attempt is zero-based; random returns a float in [0, 1).
func backoffDelay(attempt int, min, max time.Duration, random func() float64) time.Duration {
	if min <= 0 {
		min = time.Millisecond
	}
	if max < min {
		max = min
	}
	delay := min
	for i := 0; i < attempt && delay < max; i++ {
		if delay > max/2 {
			delay = max
			break
		}
		delay *= 2
	}
	if delay > max {
		delay = max
	}
	half := delay / 2
	return half + time.Duration(random()*float64(delay-half))
}

// retryDelay is backoffDelay with the shared minimum, maximum and a fresh
// random sample.
func retryDelay(attempt int) time.Duration {
	return backoffDelay(attempt, retryMin, retryMax, rand.Float64)
}
