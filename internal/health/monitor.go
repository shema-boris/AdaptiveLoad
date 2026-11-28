// Package health checks configured upstreams and tracks routing eligibility.
package health

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
)

type Settings struct {
	Interval         time.Duration `yaml:"interval"`
	Timeout          time.Duration `yaml:"timeout"`
	FailureThreshold int           `yaml:"failure_threshold"`
	SuccessThreshold int           `yaml:"success_threshold"`
}

func Defaults() Settings {
	return Settings{Interval: 5 * time.Second, Timeout: 2 * time.Second, FailureThreshold: 2, SuccessThreshold: 2}
}

func (s Settings) Validate() error {
	if s.Interval <= 0 || s.Timeout <= 0 {
		return fmt.Errorf("interval and timeout must be positive durations")
	}
	if s.FailureThreshold <= 0 || s.SuccessThreshold <= 0 {
		return fmt.Errorf("failure_threshold and success_threshold must be positive integers")
	}
	return nil
}

type State struct {
	Healthy              bool
	ConsecutiveFailures  int
	ConsecutiveSuccesses int
	LastChecked          time.Time
	LastTransition       time.Time
	HealthyTransitions   uint64
	UnhealthyTransitions uint64
}

type Monitor struct {
	mu       sync.RWMutex
	states   []State
	healthy  int
	selector *balancer.RoundRobin
	origins  []url.URL
	settings Settings
	client   *http.Client
}

func New(origins []url.URL, settings Settings, transport *http.Transport) *Monitor {
	return &Monitor{
		states:   make([]State, len(origins)),
		selector: balancer.New(len(origins)),
		origins:  append([]url.URL(nil), origins...),
		settings: settings,
		client: &http.Client{
			Transport: transport,
			Timeout:   settings.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (m *Monitor) Next() (int, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.healthy == 0 {
		return 0, false
	}
	return m.selector.NextEligible(func(index int) bool { return m.states[index].Healthy })
}

// WithEligibility provides a consistent health view during a routing decision.
// The callback must finish without network I/O and must not retain the predicate.
func (m *Monitor) WithEligibility(use func(healthy func(int) bool)) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	use(func(index int) bool { return m.states[index].Healthy })
}

func (m *Monitor) Ready() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.healthy > 0
}

func (m *Monitor) Snapshot() []State {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]State(nil), m.states...)
}

// Run starts one worker per origin and waits for them to finish on cancellation.
// Call Run once for the lifetime of a monitor.
func (m *Monitor) Run(ctx context.Context) {
	var workers sync.WaitGroup
	for index, origin := range m.origins {
		workers.Go(func() { m.watch(ctx, index, origin) })
	}
	workers.Wait()
}

func (m *Monitor) watch(ctx context.Context, index int, origin url.URL) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			ok := m.probe(ctx, origin)
			if ctx.Err() != nil {
				return
			}
			m.record(index, ok, time.Now())
			timer.Reset(m.settings.Interval)
		}
	}
}

func (m *Monitor) probe(ctx context.Context, origin url.URL) bool {
	origin.Path = "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, origin.String(), nil)
	if err != nil {
		return false
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (m *Monitor) record(index int, success bool, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := &m.states[index]
	state.LastChecked = now
	if success {
		state.ConsecutiveFailures = 0
		if state.ConsecutiveSuccesses < m.settings.SuccessThreshold {
			state.ConsecutiveSuccesses++
		}
		if !state.Healthy && state.ConsecutiveSuccesses == m.settings.SuccessThreshold {
			state.Healthy = true
			state.LastTransition = now
			state.HealthyTransitions++
			m.healthy++
		}
		return
	}
	state.ConsecutiveSuccesses = 0
	if state.ConsecutiveFailures < m.settings.FailureThreshold {
		state.ConsecutiveFailures++
	}
	if state.Healthy && state.ConsecutiveFailures == m.settings.FailureThreshold {
		state.Healthy = false
		state.LastTransition = now
		state.UnhealthyTransitions++
		m.healthy--
	}
}
