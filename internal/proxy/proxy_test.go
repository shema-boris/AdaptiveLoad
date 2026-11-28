package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/backend"
	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/health"
)

func startProxy(t *testing.T, origins ...string) string {
	t.Helper()
	settings := health.Defaults()
	settings.SuccessThreshold = 1
	handler, address := startMonitoredProxy(t, settings, origins...)
	waitFor(t, func() bool {
		for _, state := range handler.monitor.Snapshot() {
			if !state.Healthy {
				return false
			}
		}
		return true
	})
	return address
}

func startMonitoredProxy(t *testing.T, settings health.Settings, origins ...string) (*Handler, string) {
	t.Helper()
	return startConfiguredProxy(t, settings, balancer.DefaultRouting(), balancer.DefaultBreaker(), origins...)
}

func startConfiguredProxy(t *testing.T, settings health.Settings, routing balancer.RoutingSettings, breaker balancer.BreakerSettings, origins ...string) (*Handler, string) {
	t.Helper()
	var targets []url.URL
	for _, origin := range origins {
		target, err := backend.Parse(origin)
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target)
	}
	handler := NewWithRouting(targets, settings, routing, breaker)
	t.Cleanup(handler.CloseIdleConnections)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.Monitor(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return handler, srv.URL
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for health state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startBackend(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestForwarding(t *testing.T) {
	const path = "/api/a%2Fb?tag=b&tag=a&space=a+b&encoded=%2F"
	upstream := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "payload" || r.Method != http.MethodPatch || r.RequestURI != path {
			t.Errorf("unexpected request %s %s, body %q, err %v", r.Method, r.RequestURI, body, err)
		}
		host, _, _ := net.SplitHostPort(r.Host)
		if host != "127.0.0.1" {
			t.Errorf("unexpected upstream host %q", r.Host)
		}
		for key, want := range map[string]string{
			"Content-Type": "text/plain", "Authorization": "Bearer sample",
			"X-Forwarded-For": "127.0.0.1", "X-Forwarded-Host": "client.example",
			"X-Forwarded-Proto": "http", "Forwarded": "", "X-Hop": "",
		} {
			if got := r.Header.Get(key); got != want {
				t.Errorf("upstream %s = %q, want %q", key, got, want)
			}
		}
		w.Header().Set("X-Backend-ID", "first")
		w.Header().Set("Connection", "X-Response-Hop")
		w.Header().Set("X-Response-Hop", "remove")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, "reply")
	})
	proxyURL := startProxy(t, upstream)
	req, err := http.NewRequest(http.MethodPatch, proxyURL+path, strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "client.example"
	for key, value := range map[string]string{
		"Content-Type": "text/plain", "Authorization": "Bearer sample",
		"X-Forwarded-For": "192.0.2.1", "X-Forwarded-Host": "forged.example",
		"X-Forwarded-Proto": "https", "Forwarded": "for=192.0.2.1",
		"Connection": "X-Hop", "X-Hop": "remove",
	} {
		req.Header.Set(key, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "reply" || resp.StatusCode != http.StatusCreated ||
		resp.Header.Get("X-Backend-ID") != "first" || resp.Header.Get("X-Response-Hop") != "" {
		t.Fatalf("unexpected response %d %v %q (%v)", resp.StatusCode, resp.Header, body, err)
	}
}

func TestAbsoluteRequestUsesConfiguredBackend(t *testing.T) {
	var outsideCalls atomic.Int32
	outside := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		outsideCalls.Add(1)
	})
	upstream := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.RequestURI)
	})
	proxyURL, err := url.Parse(startProxy(t, upstream))
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	resp, err := client.Get(outside + "/fixed?q=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "/fixed?q=1" || outsideCalls.Load() != 0 {
		t.Fatalf("unexpected response %d %q (%v), outside calls = %d", resp.StatusCode, body, err, outsideCalls.Load())
	}
}

func TestConcurrentForwarding(t *testing.T) {
	var counts [3]atomic.Int32
	var origins []string
	for i := range counts {
		origins = append(origins, startBackend(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodHead {
				counts[i].Add(1)
			}
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	proxyURL := startProxy(t, origins...)
	client := &http.Client{Timeout: 10 * time.Second}
	var wg sync.WaitGroup
	for range 90 {
		wg.Go(func() {
			resp, err := client.Get(proxyURL)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Errorf("status = %d, want 204", resp.StatusCode)
			}
		})
	}
	wg.Wait()
	for i := range counts {
		if got := counts[i].Load(); got != 30 {
			t.Errorf("backend %d received %d requests, want 30", i, got)
		}
	}
}

func TestUnavailableBackends(t *testing.T) {
	settings := health.Defaults()
	settings.Timeout = 200 * time.Millisecond
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	failing := startBackend(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	handler, address := startMonitoredProxy(t, settings, closed.URL, failing)
	waitFor(t, func() bool {
		for _, state := range handler.monitor.Snapshot() {
			if state.ConsecutiveFailures == 0 {
				return false
			}
		}
		return true
	})
	assertStatus(t, address+"/healthz", http.StatusOK)
	assertStatus(t, address+"/readyz", http.StatusServiceUnavailable)
	assertStatus(t, address+"/demo", http.StatusServiceUnavailable)
}

func TestStartupExclusionAndRecovery(t *testing.T) {
	settings := health.Settings{Interval: 20 * time.Millisecond, Timeout: 2 * time.Second, FailureThreshold: 2, SuccessThreshold: 2}
	releaseStartup := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(releaseStartup) })
	var fail, failAll atomic.Bool
	var origins []string
	for i := range 3 {
		origins = append(origins, startBackend(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodHead {
				select {
				case <-releaseStartup:
				case <-r.Context().Done():
					return
				}
				if failAll.Load() || (i == 1 && fail.Load()) {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
			}
			w.Header().Set("X-Backend-ID", fmt.Sprint(i))
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	handler, address := startMonitoredProxy(t, settings, origins...)
	assertStatus(t, address+"/healthz", http.StatusOK)
	assertStatus(t, address+"/readyz", http.StatusServiceUnavailable)
	assertStatus(t, address, http.StatusServiceUnavailable)
	release.Do(func() { close(releaseStartup) })
	waitFor(t, func() bool {
		for _, state := range handler.monitor.Snapshot() {
			if !state.Healthy {
				return false
			}
		}
		return true
	})
	assertStatus(t, address+"/readyz", http.StatusOK)
	assertBackends(t, address, "012012")
	fail.Store(true)
	waitFor(t, func() bool { return !handler.monitor.Snapshot()[1].Healthy })
	assertBackends(t, address, "020202")
	fail.Store(false)
	waitFor(t, func() bool { return handler.monitor.Snapshot()[1].Healthy })
	assertBackends(t, address, "012012")
	failAll.Store(true)
	waitFor(t, func() bool { return !handler.monitor.Ready() })
	assertStatus(t, address+"/healthz", http.StatusOK)
	assertStatus(t, address+"/readyz", http.StatusServiceUnavailable)
	assertStatus(t, address, http.StatusServiceUnavailable)
}

func assertBackends(t *testing.T, address, want string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	var got strings.Builder
	for range len(want) {
		resp, err := client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", resp.StatusCode)
		}
		got.WriteString(resp.Header.Get("X-Backend-ID"))
	}
	if got.String() != want {
		t.Fatalf("backend sequence = %q, want %q", got.String(), want)
	}
}

func assertStatus(t *testing.T, address string, want int) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != want {
		t.Errorf("GET %s = %d, want %d", address, resp.StatusCode, want)
	}
}
