package proxy

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/health"
)

const trialTimeout = 30 * time.Second

type Handler struct {
	upstreams []*httputil.ReverseProxy
	origins   []string
	monitor   *health.Monitor
	router    *balancer.Router
	strategy  string
	transport *http.Transport
}

func New(targets []url.URL) *Handler {
	return NewWithHealth(targets, health.Defaults())
}

func NewWithHealth(targets []url.URL, settings health.Settings) *Handler {
	return NewWithRouting(targets, settings, balancer.DefaultRouting(), balancer.DefaultBreaker())
}

func NewWithRouting(targets []url.URL, settings health.Settings, routing balancer.RoutingSettings, breaker balancer.BreakerSettings) *Handler {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	h := &Handler{
		monitor:   health.New(targets, settings, transport),
		router:    balancer.NewRouter(len(targets), routing, breaker),
		strategy:  routing.Strategy,
		transport: transport,
	}
	for _, target := range targets {
		h.origins = append(h.origins, target.String())
		h.upstreams = append(h.upstreams, &httputil.ReverseProxy{
			Transport: observingTransport{base: transport},
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(&target)
				r.Out.URL.Opaque = ""
				r.Out.URL.User = nil
				r.SetXForwarded()
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				o, _ := r.Context().Value(observationKey{}).(*observation)
				if o != nil && o.client.Err() != nil {
					return
				}
				log.Printf("upstream %s: %v", target.Host, err)
				var timeout net.Error
				if errors.Is(r.Context().Err(), context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
					http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
					return
				}
				http.Error(w, "bad gateway", http.StatusBadGateway)
			},
		})
	}
	return h
}

// Monitor runs active health checking until ctx is canceled.
func (h *Handler) Monitor(ctx context.Context) {
	h.monitor.Run(ctx)
}

func (h *Handler) CloseIdleConnections() {
	h.transport.CloseIdleConnections()
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/healthz" || h.ready() {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	var assignment balancer.Assignment
	var ok bool
	h.monitor.WithEligibility(func(healthy func(int) bool) {
		assignment, ok = h.router.Acquire(time.Now(), healthy)
	})
	if !ok {
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}
	start := time.Now()
	client := r.Context()
	upstream := client
	if assignment.Trial {
		var cancel context.CancelFunc
		upstream, cancel = context.WithTimeout(client, trialTimeout)
		defer cancel()
		deadline, _ := upstream.Deadline()
		controller := http.NewResponseController(w)
		if controller.SetReadDeadline(deadline) == nil {
			defer controller.SetReadDeadline(time.Time{})
		}
		if controller.SetWriteDeadline(deadline.Add(time.Second)) == nil {
			defer controller.SetWriteDeadline(time.Time{})
		}
	}
	observed := observation{client: client}
	defer func() {
		now := time.Now()
		h.router.Complete(assignment, observed.outcome(upstream), now.Sub(start), observed.headerLatency, now)
	}()
	ctx := context.WithValue(upstream, observationKey{}, &observed)
	h.upstreams[assignment.Index].ServeHTTP(w, r.WithContext(ctx))
}

func (h *Handler) ready() bool {
	var ready bool
	h.monitor.WithEligibility(func(healthy func(int) bool) {
		ready = h.router.Ready(time.Now(), healthy)
	})
	return ready
}

type BackendSnapshot struct {
	Origin  string
	Healthy bool
	balancer.BackendStats
}

type RoutingSnapshot struct {
	Strategy string
	Backends []BackendSnapshot
}

// Snapshot returns diagnostic counters without exposing a public HTTP endpoint.
func (h *Handler) Snapshot() RoutingSnapshot {
	snapshot := RoutingSnapshot{Strategy: h.strategy, Backends: make([]BackendSnapshot, len(h.origins))}
	h.monitor.WithEligibility(func(healthy func(int) bool) {
		for i, stats := range h.router.Snapshot() {
			snapshot.Backends[i] = BackendSnapshot{Origin: h.origins[i], Healthy: healthy(i), BackendStats: stats}
		}
	})
	return snapshot
}
