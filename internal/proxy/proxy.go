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

	"github.com/shema-boris/AdaptiveLoad/internal/health"
)

type Handler struct {
	upstreams []*httputil.ReverseProxy
	monitor   *health.Monitor
	transport *http.Transport
}

func New(targets []url.URL) *Handler {
	return NewWithHealth(targets, health.Defaults())
}

func NewWithHealth(targets []url.URL, settings health.Settings) *Handler {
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
		transport: transport,
	}
	for _, target := range targets {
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
		if r.URL.Path == "/healthz" || h.monitor.Ready() {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}
	index, ok := h.monitor.Next()
	if !ok {
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}
	h.upstreams[index].ServeHTTP(w, r)
}
