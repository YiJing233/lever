package app

import (
	"testing"
	"time"
)

func TestUsageRetryDelayBackoff(t *testing.T) {
	want := []time.Duration{
		30 * time.Second,
		1 * time.Minute,
		2 * time.Minute,
		4 * time.Minute,
		8 * time.Minute,
		15 * time.Minute,
		15 * time.Minute,
	}
	for i, exp := range want {
		streak := i + 1
		if got := usageRetryDelay(streak); got != exp {
			t.Fatalf("usageRetryDelay(%d) = %v, want %v", streak, got, exp)
		}
	}
}
