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
)

type Handler struct {
	targets   []url.URL
	upstreams []*httputil.ReverseProxy
	selector  *balancer.RoundRobin
	transport *http.Transport
}

func New(targets []url.URL) *Handler {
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
		targets:   append([]url.URL(nil), targets...),
		selector:  balancer.New(len(targets)),
		transport: transport,
	}
	for _, target := range h.targets {
		h.upstreams = append(h.upstreams, &httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(&target)
				r.Out.URL.Opaque = ""
				r.Out.URL.User = nil
				r.SetXForwarded()
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if r.Context().Err() != nil {
					return
				}
				log.Printf("upstream %s: %v", target.Host, err)
				var timeout net.Error
				if errors.As(err, &timeout) && timeout.Timeout() {
					http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
					return
				}
				http.Error(w, "bad gateway", http.StatusBadGateway)
			},
		})
	}
	return h
}

func (h *Handler) CloseIdleConnections() {
	h.transport.CloseIdleConnections()
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if h.available(r.Context()) {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}
	index, ok := h.selector.Next()
	if !ok {
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}
	h.upstreams[index].ServeHTTP(w, r)
}

func (h *Handler) available(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	results := make(chan bool, len(h.targets))
	for _, target := range h.targets {
		go func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodHead, target.String(), nil)
			if err != nil {
				results <- false
				return
			}
			resp, err := h.transport.RoundTrip(req)
			if err != nil {
				results <- false
				return
			}
			resp.Body.Close()
			results <- resp.StatusCode < 500
		}()
	}
	for range h.targets {
		select {
		case ok := <-results:
			if ok {
				return true
			}
		case <-ctx.Done():
			return false
		}
	}
	return false
}
