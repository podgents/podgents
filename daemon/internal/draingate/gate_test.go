package draingate

import (
	"testing"
	"time"
)

func TestGateRefusesNewWorkWhilePaused(t *testing.T) {
	gate := New()
	if !gate.Enter() {
		t.Fatal("open gate must accept work")
	}
	gate.Pause()
	if gate.Enter() {
		t.Fatal("paused gate must refuse new work")
	}
	if gate.Idle() {
		t.Fatal("gate with in-flight work is not idle")
	}
	gate.Exit()
	if !gate.Idle() {
		t.Fatal("paused gate without work is idle")
	}
	gate.Resume()
	if got := gate.Active(); got != 0 {
		t.Fatalf("active = %d", got)
	}
}

func TestWaitIdleTimeout(t *testing.T) {
	gate := New()
	if !gate.Enter() {
		t.Fatal("open gate must accept work")
	}
	gate.Pause()
	if gate.WaitIdle(30*time.Millisecond, 5*time.Millisecond) {
		t.Fatal("must not report idle while work is in flight")
	}
	gate.Exit()
	if !gate.WaitIdle(30*time.Millisecond, 5*time.Millisecond) {
		t.Fatal("must report idle after work finishes")
	}
}
