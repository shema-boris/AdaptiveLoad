package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
)

type observationKey struct{}

type observation struct {
	client        context.Context
	uploadError   atomic.Bool
	status        int
	upstreamError bool
	headerLatency time.Duration
}

type observingTransport struct {
	base http.RoundTripper
}

func (t observingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	o, _ := r.Context().Value(observationKey{}).(*observation)
	if o == nil {
		return t.base.RoundTrip(r)
	}
	if r.Body != nil && r.Body != http.NoBody {
		out := *r
		out.Body = observedUpload{ReadCloser: r.Body, failed: &o.uploadError}
		r = &out
	}
	start := time.Now()
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		o.upstreamError = true
		return resp, err
	}
	o.headerLatency = time.Since(start)
	o.status = resp.StatusCode
	// Protocol upgrades require the original read/write body.
	if resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body = observedBody{ReadCloser: resp.Body, observation: o}
	}
	return resp, nil
}

type observedUpload struct {
	io.ReadCloser
	failed *atomic.Bool
}

func (b observedUpload) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.failed.Store(true)
	}
	return n, err
}

type observedBody struct {
	io.ReadCloser
	observation *observation
}

func (b observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.observation.upstreamError = true
	}
	return n, err
}

func (o *observation) outcome(upstream context.Context) balancer.Outcome {
	if o.client.Err() != nil || o.uploadError.Load() {
		return balancer.Neutral
	}
	if o.upstreamError || o.status >= 500 || errors.Is(upstream.Err(), context.DeadlineExceeded) {
		return balancer.Failure
	}
	if o.status != 0 {
		return balancer.Success
	}
	return balancer.Neutral
}
