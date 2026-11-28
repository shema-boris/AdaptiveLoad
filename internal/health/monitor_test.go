package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTransitions(t *testing.T) {
	m := New([]url.URL{{}}, Defaults(), new(http.Transport))
	start := time.Now()
	for i, step := range []struct {
		ok, healthy         bool
		failures, successes int
		up, down            uint64
		transition          int
	}{
		{true, false, 0, 1, 0, 0, 0},
		{false, false, 1, 0, 0, 0, 0},
		{true, false, 0, 1, 0, 0, 0},
		{true, true, 0, 2, 1, 0, 4},
		{false, true, 1, 0, 1, 0, 4},
		{true, true, 0, 1, 1, 0, 4},
		{false, true, 1, 0, 1, 0, 4},
		{false, false, 2, 0, 1, 1, 8},
		{false, false, 2, 0, 1, 1, 8},
		{true, false, 0, 1, 1, 1, 8},
		{true, true, 0, 2, 2, 1, 11},
	} {
		now := start.Add(time.Duration(i+1) * time.Second)
		m.record(0, step.ok, now)
		state := m.Snapshot()[0]
		var transition time.Time
		if step.transition > 0 {
			transition = start.Add(time.Duration(step.transition) * time.Second)
		}
		want := State{step.healthy, step.failures, step.successes, now, transition, step.up, step.down}
		if state != want || m.Ready() != step.healthy {
			t.Fatalf("step %d: got %+v, want %+v", i+1, state, want)
		}
	}
}

func TestProbes(t *testing.T) {
	var redirected atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Store(true)
	}))
	defer destination.Close()
	var status atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/" {
			t.Errorf("unexpected probe %s %s", r.Method, r.URL.Path)
		}
		if code := status.Load(); code != 0 {
			w.Header().Set("Location", destination.URL)
			w.WriteHeader(int(code))
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	origin, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	settings := Defaults()
	settings.Timeout = 250 * time.Millisecond
	transport := new(http.Transport)
	defer transport.CloseIdleConnections()
	m := New([]url.URL{*origin}, settings, transport)
	for _, code := range []int32{204, 302, 404, 503, 0} {
		status.Store(code)
		if got := m.probe(t.Context(), *origin); got != (code == 204) {
			t.Errorf("probe for status %d: success = %t", code, got)
		}
	}
	if redirected.Load() {
		t.Fatal("probe followed a redirect")
	}
}

func TestRunCancelsInFlightProbe(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	origin, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	settings := Defaults()
	settings.Timeout = time.Minute
	transport := new(http.Transport)
	defer transport.CloseIdleConnections()
	m := New([]url.URL{*origin}, settings, transport)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("probe did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("monitor did not stop")
	}
	if state := m.Snapshot()[0]; state != (State{}) {
		t.Fatalf("shutdown probe was recorded: %+v", state)
	}
}

func TestConcurrentSelectionAndUpdates(t *testing.T) {
	m := New(make([]url.URL, 3), Defaults(), new(http.Transport))
	now := time.Now()
	m.record(0, true, now)
	m.record(0, true, now)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 100 {
			m.record(1, true, now)
			m.record(1, true, now)
			m.record(1, false, now)
			m.record(1, false, now)
		}
	})
	for range 10 {
		wg.Go(func() {
			for range 100 {
				if index, ok := m.Next(); !ok || (index != 0 && index != 1) || !m.Ready() {
					t.Errorf("unexpected routing result (%d, %t)", index, ok)
				}
				if !m.Snapshot()[0].Healthy {
					t.Error("always healthy backend became unhealthy")
				}
			}
		})
	}
	wg.Wait()
}
