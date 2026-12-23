package main

import (
	"testing"
	"time"
)

func TestShutdownGraceCoversTheProcessTimeout(t *testing.T) {
	for timeout, want := range map[time.Duration]time.Duration{
		0:                15 * time.Second,
		5 * time.Second:  15 * time.Second,
		20 * time.Second: 25 * time.Second,
		time.Minute:      65 * time.Second,
	} {
		if got := shutdownGrace(timeout); got != want {
			t.Errorf("shutdownGrace(%v) = %v, want %v", timeout, got, want)
		}
	}
}
