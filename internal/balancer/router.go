package balancer

import (
	"math"
	"sync"
	"time"
)

const (
	initialLatency = 100 * time.Millisecond
	minimumLatency = time.Millisecond
	exploreAfter   = 10 * time.Second
	trialEvery     = 4
)

type Assignment struct {
	Index      int
	Trial      bool
	generation uint64
}

type BackendStats struct {
	Selections        uint64
	InFlight          int
	LastSelected      time.Time
	LastDuration      time.Duration
	LastHeaderLatency time.Duration
	EWMALatency       time.Duration
	Circuit           Circuit
	Transitions       uint64
	LastTransition    time.Time
	RetryAt           time.Time
	TrialsInFlight    int
}

type backendState struct {
	stats   BackendStats
	latency float64
	breaker circuitBreaker
}

type Router struct {
	mu         sync.Mutex
	backends   []backendState
	order      *RoundRobin
	trialOrder *RoundRobin
	routing    RoutingSettings
	breaker    BreakerSettings
	selections uint64
}

func NewRouter(size int, routing RoutingSettings, breaker BreakerSettings) *Router {
	r := &Router{backends: make([]backendState, size), order: New(size), trialOrder: New(size), routing: routing, breaker: breaker}
	for i := range r.backends {
		r.backends[i].breaker.state = Closed
	}
	return r
}

func (r *Router) Acquire(now time.Time, healthy func(int) bool) (Assignment, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	eligible := func(index int) bool {
		return healthy(index) && r.backends[index].breaker.canAdmit(now, r.breaker)
	}
	pick := eligible
	order := r.order
	if r.routing.Strategy != StrategyRoundRobin {
		preferTrial := r.selections%trialEvery == trialEvery-1
		best := math.Inf(1)
		for i := range r.backends {
			if eligible(i) {
				best = min(best, r.score(&r.backends[i], now, preferTrial))
			}
		}
		if math.IsInf(best, 0) {
			order = r.trialOrder
		}
		pick = func(i int) bool { return eligible(i) && r.score(&r.backends[i], now, preferTrial) == best }
	}
	index, ok := order.NextEligible(pick)
	if !ok {
		return Assignment{}, false
	}
	b := &r.backends[index]
	if b.breaker.state == Open {
		b.breaker.transition(HalfOpen, now, r.breaker)
	}
	trial := b.breaker.state == HalfOpen
	if trial {
		b.breaker.trialsInFlight++
	}
	b.stats.Selections++
	r.selections++
	b.stats.InFlight++
	b.stats.LastSelected = now
	return Assignment{Index: index, Trial: trial, generation: b.breaker.generation}, true
}

func (r *Router) score(b *backendState, now time.Time, preferTrial bool) float64 {
	// Give trials a bounded share when a closed circuit is available.
	if b.breaker.state != Closed {
		if preferTrial {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	switch r.routing.Strategy {
	case StrategyLeastConnections:
		return float64(b.stats.InFlight)
	case StrategyEWMA:
		if b.stats.InFlight == 0 && (b.stats.Selections == 0 || now.Sub(b.stats.LastSelected) >= exploreAfter) {
			return -1
		}
		latency := b.latency
		if latency == 0 {
			latency = float64(initialLatency)
		}
		// Scale all scores by the same factor to keep large sensitivities finite.
		sensitivity := r.routing.LoadSensitivity
		scale := 1 + sensitivity
		return latency * (1/scale + (sensitivity/scale)*float64(b.stats.InFlight))
	default:
		return 0
	}
}

func (r *Router) Ready(now time.Time, healthy func(int) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.backends {
		if healthy(i) && r.backends[i].breaker.canAdmit(now, r.breaker) {
			return true
		}
	}
	return false
}

// Complete releases an assignment. Call exactly once for every acquisition.
func (r *Router) Complete(a Assignment, outcome Outcome, duration, headerLatency time.Duration, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := &r.backends[a.Index]
	b.stats.InFlight--
	b.stats.LastDuration = duration
	b.stats.LastHeaderLatency = headerLatency
	if outcome == Success && headerLatency > 0 && a.generation == b.breaker.generation {
		sample := float64(max(headerLatency, minimumLatency))
		if b.latency == 0 {
			b.latency = sample
		} else {
			b.latency += r.routing.EWMAAlpha * (sample - b.latency)
		}
	}
	b.breaker.complete(a, outcome, now, r.breaker)
}

func (r *Router) Snapshot() []BackendStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := make([]BackendStats, len(r.backends))
	for i, b := range r.backends {
		stats[i] = b.stats
		stats[i].EWMALatency = time.Duration(b.latency)
		stats[i].Circuit = b.breaker.state
		stats[i].Transitions = b.breaker.generation
		stats[i].LastTransition = b.breaker.lastTransition
		stats[i].RetryAt = b.breaker.retryAt
		stats[i].TrialsInFlight = b.breaker.trialsInFlight
	}
	return stats
}
