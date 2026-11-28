package balancer

import (
	"testing"
	"time"
)

func TestCircuitTransitions(t *testing.T) {
	settings := BreakerSettings{FailureThreshold: 2, Cooldown: time.Second, HalfOpenLimit: 1, HalfOpenSuccesses: 2}
	r := NewRouter(1, DefaultRouting(), settings)
	now := time.Now()
	stale := acquire(t, r, now, 0)
	for _, outcome := range []Outcome{Failure, Success, Failure, Neutral} {
		r.Complete(acquire(t, r, now, 0), outcome, 0, 0, now)
		if r.Snapshot()[0].Circuit != Closed {
			t.Fatal("opened before threshold")
		}
	}
	r.Complete(acquire(t, r, now, 0), Failure, 0, 0, now)
	if state := r.Snapshot()[0]; state.Circuit != Open || !state.RetryAt.Equal(now.Add(time.Second)) || state.Transitions != 1 {
		t.Fatalf("unexpected open circuit: %+v", state)
	}
	if _, ok := r.Acquire(now, allHealthy); ok || r.Ready(now, allHealthy) {
		t.Fatal("open circuit accepted traffic before cooldown")
	}
	now = now.Add(time.Second)
	if !r.Ready(now, allHealthy) || r.Snapshot()[0].Circuit != Open {
		t.Fatal("readiness failed to detect trial availability without consuming it")
	}
	trial := acquire(t, r, now, 0)
	if !trial.Trial || r.Snapshot()[0].Circuit != HalfOpen || r.Ready(now, allHealthy) {
		t.Fatal("half-open trial did not reserve the only slot")
	}
	r.Complete(stale, Failure, 0, 0, now)
	r.Complete(trial, Neutral, 0, 0, now)
	for i := range 2 {
		r.Complete(acquire(t, r, now, 0), Success, 0, 0, now)
		if i == 0 && r.Snapshot()[0].Circuit != HalfOpen {
			t.Fatal("half-open circuit closed after one successful trial")
		}
	}
	if state := r.Snapshot()[0]; state.Circuit != Closed || state.Transitions != 3 || state.InFlight != 0 || state.TrialsInFlight != 0 {
		t.Fatalf("unexpected recovered state: %+v", state)
	}
}

func TestFailedHalfOpenTrialAndStaleCompletion(t *testing.T) {
	settings := BreakerSettings{FailureThreshold: 1, Cooldown: time.Second, HalfOpenLimit: 2, HalfOpenSuccesses: 1}
	r := NewRouter(1, DefaultRouting(), settings)
	now := time.Now()
	r.Complete(acquire(t, r, now, 0), Failure, 0, 0, now)
	now = now.Add(time.Second)
	first := acquire(t, r, now, 0)
	second := acquire(t, r, now, 0)
	if _, ok := r.Acquire(now, allHealthy); ok {
		t.Fatal("trial concurrency exceeded")
	}
	r.Complete(first, Success, 0, 0, now)
	if r.Snapshot()[0].Circuit != HalfOpen {
		t.Fatal("closed while a trial could still fail")
	}
	r.Complete(second, Failure, 0, 0, now)
	if r.Snapshot()[0].Circuit != Open {
		t.Fatal("failed trial did not reopen the circuit")
	}
	now = now.Add(time.Second)
	first = acquire(t, r, now, 0)
	second = acquire(t, r, now, 0)
	r.Complete(first, Failure, 0, 0, now)
	now = now.Add(time.Second)
	next := acquire(t, r, now, 0)
	if _, ok := r.Acquire(now, allHealthy); ok {
		t.Fatal("older trial no longer counted toward the concurrency limit")
	}
	r.Complete(second, Failure, 0, 0, now)
	r.Complete(next, Success, 0, 0, now)
	if stats := r.Snapshot()[0]; stats.Circuit != Closed || stats.InFlight != 0 {
		t.Fatalf("unexpected state after stale trial completion: %+v", stats)
	}
}

func TestRankedRoutingLimitsTrialPreference(t *testing.T) {
	routing := DefaultRouting()
	routing.Strategy = StrategyEWMA
	settings := BreakerSettings{FailureThreshold: 1, Cooldown: time.Millisecond, HalfOpenLimit: 1, HalfOpenSuccesses: 1}
	r := NewRouter(3, routing, settings)
	now := time.Now()
	r.Complete(acquire(t, r, now, 0), Failure, 0, 0, now)
	r.Complete(acquire(t, r, now, 1), Failure, 0, 0, now)
	for i, want := range []int{2, 0, 2, 2, 2, 1, 2, 2, 2, 0} {
		now = now.Add(time.Second)
		a := acquire(t, r, now, want)
		if want != 2 {
			if !a.Trial {
				t.Fatalf("selection %d did not reserve a trial", i)
			}
			r.Complete(a, Failure, 0, 0, now)
		} else {
			r.Complete(a, Success, time.Millisecond, time.Millisecond, now)
		}
	}
}
