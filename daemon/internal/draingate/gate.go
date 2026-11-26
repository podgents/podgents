// Package draingate is the pre-upgrade drain gate: it pauses claiming new work and waits for in-flight work to finish.
//
// Why: a daemon upgrade restarts the process, which interrupts running tasks and forces them to be closed as "result unknown".
// Rather than killing processes during the upgrade, stop claiming, let in-flight work end naturally, then activate the new version.
//
// Semantics:
//   - Enter still succeeds after Pause: in-flight work must be able to exit normally;
//   - Enter/Exit must come in pairs (defer Exit);
//   - Idle means "paused with no in-flight work", which is when activation is safe;
//   - The gate only affects this process's claim loop; it does not modify control-plane state or persist—it resets on restart.
package draingate

import (
	"sync/atomic"
	"time"
)

// Gate is a claim gate that the upgrade flow can pause.
type Gate struct {
	paused atomic.Bool
	active atomic.Int64
}

// New returns a gate that is open by default.
func New() *Gate { return &Gate{} }

// Pause pauses claiming new work; repeated calls are idempotent.
func (g *Gate) Pause() {
	if g != nil {
		g.paused.Store(true)
	}
}

// Resume resumes claiming; use only when activation fails and the process is not restarted.
func (g *Gate) Resume() {
	if g != nil {
		g.paused.Store(false)
	}
}

// Paused reports whether claiming is paused.
func (g *Gate) Paused() bool {
	return g != nil && g.paused.Load()
}

// Enter records one in-flight unit of work. It returns false if the gate is paused, meaning the caller must not start new work.
// Note: the caller decides whether to start, so the pause check and Enter must happen in the same place in the caller
// to prevent the upgrade flow from slipping in between the check and the enter.
func (g *Gate) Enter() bool {
	if g == nil {
		return true
	}
	if g.paused.Load() {
		return false
	}
	g.active.Add(1)
	return true
}

// Exit releases one in-flight unit of work.
func (g *Gate) Exit() {
	if g != nil {
		g.active.Add(-1)
	}
}

// Active returns the current number of in-flight units of work.
func (g *Gate) Active() int64 {
	if g == nil {
		return 0
	}
	return g.active.Load()
}

// Idle reports "paused with no in-flight work".
func (g *Gate) Idle() bool {
	return g.Paused() && g.Active() == 0
}

// WaitIdle waits up to limit for the gate to become idle, polling at poll.
// It reports whether the gate is idle; the caller must call Pause first.
func (g *Gate) WaitIdle(limit time.Duration, poll time.Duration) bool {
	if g == nil {
		return true
	}
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	deadline := time.Now().Add(limit)
	for {
		if g.Idle() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(poll)
	}
}
