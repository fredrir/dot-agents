package client

import (
	"math/rand/v2"
	"time"
)

const (
	retryMin = 250 * time.Millisecond
	retryMax = 10 * time.Second
	maxUnavailable = 5
)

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

func retryDelay(attempt int) time.Duration {
	return backoffDelay(attempt, retryMin, retryMax, rand.Float64)
}
