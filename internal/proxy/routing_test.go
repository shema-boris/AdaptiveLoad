package proxy

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/health"
)

func startRoutingProxy(t *testing.T, strategy string, breaker balancer.BreakerSettings, origins ...string) (*Handler, string) {
	t.Helper()
	probes := health.Defaults()
	probes.SuccessThreshold = 1
	routing := balancer.DefaultRouting()
	routing.Strategy = strategy
	handler, address := startConfiguredProxy(t, probes, routing, breaker, origins...)
	waitFor(t, func() bool {
		for _, b := range handler.Snapshot().Backends {
			if !b.Healthy {
				return false
			}
		}
		return true
	})
	return handler, address
}

func TestLeastConnectionsAndCancellation(t *testing.T) {
	started := make(chan struct{})
	slow := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		close(started)
		<-r.Context().Done()
	})
	fast := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend-ID", "1")
		w.WriteHeader(http.StatusNoContent)
	})
	breaker := balancer.DefaultBreaker()
	breaker.FailureThreshold = 1
	h, address := startRoutingProxy(t, balancer.StrategyLeastConnections, breaker, slow, fast)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/slow", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("slow request did not start")
	}
	if snapshot := h.Snapshot(); snapshot.Strategy != balancer.StrategyLeastConnections || snapshot.Backends[0].InFlight != 1 {
		t.Fatalf("missing in-flight reservation: %+v", snapshot)
	}
	assertBackends(t, address, "1111")
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled request unexpectedly succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled request did not return")
	}
	waitFor(t, func() bool { return h.Snapshot().Backends[0].InFlight == 0 })
	if b := h.Snapshot().Backends[0]; b.Circuit != balancer.Closed || b.LastDuration <= 0 {
		t.Fatalf("cancellation affected circuit or lost duration: %+v", b)
	}
}

func TestAdaptiveRoutingWithSlowBackend(t *testing.T) {
	var origins []string
	for i, delay := range []time.Duration{0, 100 * time.Millisecond} {
		origins = append(origins, startBackend(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodHead {
				time.Sleep(delay)
			}
			w.Header().Set("X-Backend-ID", string(rune('0'+i)))
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	h, address := startRoutingProxy(t, balancer.StrategyEWMA, balancer.DefaultBreaker(), origins...)
	assertBackends(t, address, "01")
	waitFor(t, func() bool { return h.Snapshot().Backends[1].EWMALatency > 0 })
	assertBackends(t, address, "0000")
}

func TestCircuitHealthIndependenceAndRecovery(t *testing.T) {
	var status atomic.Int32
	origin := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(int(status.Load()))
	})
	breaker := balancer.BreakerSettings{FailureThreshold: 1, Cooldown: time.Second, HalfOpenLimit: 1, HalfOpenSuccesses: 2}
	h, address := startRoutingProxy(t, balancer.StrategyRoundRobin, breaker, origin)
	state := func() BackendSnapshot { return h.Snapshot().Backends[0] }
	status.Store(http.StatusNotFound)
	assertStatus(t, address, http.StatusNotFound)
	if state().Circuit != balancer.Closed {
		t.Fatal("4xx opened the breaker")
	}
	status.Store(http.StatusBadGateway)
	assertStatus(t, address, http.StatusBadGateway)
	waitFor(t, func() bool { return state().Circuit == balancer.Open })
	assertStatus(t, address+"/healthz", http.StatusOK)
	assertStatus(t, address+"/readyz", http.StatusServiceUnavailable)
	assertStatus(t, address, http.StatusServiceUnavailable)
	if !state().Healthy {
		t.Fatal("request failures changed active health")
	}
	waitFor(t, h.ready)
	assertStatus(t, address, http.StatusBadGateway)
	waitFor(t, func() bool { return state().Transitions == 3 && state().Circuit == balancer.Open })
	status.Store(http.StatusNoContent)
	waitFor(t, h.ready)
	assertStatus(t, address, http.StatusNoContent)
	waitFor(t, func() bool { return state().InFlight == 0 })
	if state().Circuit != balancer.HalfOpen {
		t.Fatal("circuit closed after just one successful trial")
	}
	assertStatus(t, address, http.StatusNoContent)
	waitFor(t, func() bool { return state().Circuit == balancer.Closed })
	assertStatus(t, address+"/readyz", http.StatusOK)
}

func TestConnectionFailureReleasesReservation(t *testing.T) {
	var received atomic.Int32
	origin := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		received.Add(1)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	})
	breaker := balancer.DefaultBreaker()
	breaker.FailureThreshold = 1
	h, address := startRoutingProxy(t, balancer.StrategyRoundRobin, breaker, origin)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(address, "text/plain", strings.NewReader("write once"))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || received.Load() != 1 {
		t.Fatalf("status %d, upstream requests %d", resp.StatusCode, received.Load())
	}
	waitFor(t, func() bool { return h.Snapshot().Backends[0].Circuit == balancer.Open })
	if b := h.Snapshot().Backends[0]; b.InFlight != 0 || !b.Healthy {
		t.Fatalf("unexpected backend after network failure: %+v", b)
	}
}

func TestUpstreamBodyFailureReleasesReservation(t *testing.T) {
	origin := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, "partial")
	})
	breaker := balancer.DefaultBreaker()
	breaker.FailureThreshold = 1
	h, address := startRoutingProxy(t, balancer.StrategyRoundRobin, breaker, origin)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(address)
	if resp != nil {
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("truncated upstream response arrived without an error")
	}
	waitFor(t, func() bool { return h.Snapshot().Backends[0].Circuit == balancer.Open })
	if b := h.Snapshot().Backends[0]; b.InFlight != 0 || b.EWMALatency != 0 {
		t.Fatalf("truncated response leaked a reservation or added a latency sample: %+v", b)
	}
}
