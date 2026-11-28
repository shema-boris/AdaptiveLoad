package balancer

import (
	"sync"
	"testing"
	"time"
)

func allHealthy(int) bool { return true }

func acquire(t *testing.T, r *Router, now time.Time, want int) Assignment {
	t.Helper()
	a, ok := r.Acquire(now, allHealthy)
	if !ok || a.Index != want {
		t.Fatalf("assignment = %+v, %t; want backend %d", a, ok, want)
	}
	return a
}

func TestLeastConnections(t *testing.T) {
	settings := DefaultRouting()
	settings.Strategy = StrategyLeastConnections
	r := NewRouter(3, settings, DefaultBreaker())
	now := time.Now()
	first := acquire(t, r, now, 0)
	second := acquire(t, r, now, 1)
	third := acquire(t, r, now, 2)
	r.Complete(second, Neutral, time.Millisecond, 0, now)
	second = acquire(t, r, now, 1)
	for _, a := range []Assignment{first, second, third} {
		r.Complete(a, Success, time.Millisecond, time.Millisecond, now)
	}
	stats := r.Snapshot()
	for i, want := range []uint64{1, 2, 1} {
		if stats[i].InFlight != 0 || stats[i].Selections != want {
			t.Fatalf("backend %d = %+v, want zero in-flight and %d selections", i, stats[i], want)
		}
	}
}

func TestEWMA(t *testing.T) {
	settings := DefaultRouting()
	settings.Strategy = StrategyEWMA
	settings.EWMAAlpha = 0.25
	r := NewRouter(2, settings, DefaultBreaker())
	now := time.Now()
	first := acquire(t, r, now, 0)
	r.Complete(first, Success, 50*time.Millisecond, 20*time.Millisecond, now)
	second := acquire(t, r, now, 1)
	r.Complete(second, Success, 100*time.Millisecond, 80*time.Millisecond, now)
	first = acquire(t, r, now, 0)
	r.Complete(first, Success, 70*time.Millisecond, 60*time.Millisecond, now)
	if stats := r.Snapshot()[0]; stats.EWMALatency != 30*time.Millisecond || stats.LastDuration != 70*time.Millisecond || stats.LastHeaderLatency != 60*time.Millisecond {
		t.Fatalf("unexpected observation: %+v", stats)
	}
	now = now.Add(time.Second)
	first = acquire(t, r, now, 0)
	r.Complete(first, Neutral, time.Millisecond, time.Millisecond, now)
	now = now.Add(9 * time.Second)
	second = acquire(t, r, now, 1)
	r.Complete(second, Success, 2*time.Millisecond, 2*time.Millisecond, now)
	if stats := r.Snapshot()[1]; stats.EWMALatency != 60500*time.Microsecond {
		t.Fatalf("unexpected refreshed estimate: %+v", stats)
	}
}

func TestEWMALoadSensitivity(t *testing.T) {
	for _, sensitivity := range []float64{0, 2} {
		settings := DefaultRouting()
		settings.Strategy, settings.LoadSensitivity = StrategyEWMA, sensitivity
		r := NewRouter(2, settings, DefaultBreaker())
		now := time.Now()
		fast := acquire(t, r, now, 0)
		r.Complete(fast, Success, 10*time.Millisecond, 10*time.Millisecond, now)
		slow := acquire(t, r, now, 1)
		r.Complete(slow, Success, 20*time.Millisecond, 20*time.Millisecond, now)
		fast = acquire(t, r, now, 0)
		want := 0
		if sensitivity > 0 {
			want = 1
		}
		next := acquire(t, r, now, want)
		r.Complete(next, Neutral, 0, 0, now)
		r.Complete(fast, Neutral, 0, 0, now)
	}
}

func TestConcurrentRoutingReservations(t *testing.T) {
	for _, strategy := range []string{StrategyRoundRobin, StrategyLeastConnections, StrategyEWMA} {
		t.Run(strategy, func(t *testing.T) {
			settings := DefaultRouting()
			settings.Strategy = strategy
			r := NewRouter(3, settings, DefaultBreaker())
			now := time.Now()
			assignments := make(chan Assignment, 90)
			var wg sync.WaitGroup
			for range cap(assignments) {
				wg.Go(func() {
					a, ok := r.Acquire(now, allHealthy)
					if !ok {
						t.Error("no available backend")
						return
					}
					assignments <- a
				})
			}
			wg.Wait()
			close(assignments)
			for i, stats := range r.Snapshot() {
				if stats.InFlight != 30 {
					t.Errorf("backend %d has %d in-flight requests, want 30", i, stats.InFlight)
				}
			}
			for a := range assignments {
				wg.Go(func() { r.Complete(a, Success, time.Millisecond, time.Millisecond, now) })
			}
			wg.Wait()
			for i, stats := range r.Snapshot() {
				if stats.InFlight != 0 {
					t.Errorf("backend %d leaked %d reservations", i, stats.InFlight)
				}
			}
		})
	}
}
