package loadgen

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistogram(t *testing.T) {
	var h Histogram
	if got := h.Quantile(0.95); got != 0 {
		t.Fatalf("empty histogram p95 = %v", got)
	}
	for us := 1; us <= 100; us++ {
		h.Record(time.Duration(us) * time.Microsecond)
	}
	if got := h.percentiles(); got != (Percentiles{P50: 0.051, P95: 0.095, P99: 0.099}) {
		t.Fatalf("unexpected bucket bounds: %+v", got)
	}
	var long Histogram
	long.Record(60 * time.Second)
	if got := long.Quantile(0.99); got < 60000 || got > 63750 {
		t.Fatalf("large sample out of bounds: %v", got)
	}
}

func TestDeterministicArrivals(t *testing.T) {
	want := []time.Duration{0, 125 * time.Millisecond, 250 * time.Millisecond, 375 * time.Millisecond, time.Second}
	for i, offset := range want {
		if got := arrival(int64(i), 4, true); got != offset {
			t.Errorf("burst arrival %d = %s, want %s", i, got, offset)
		}
		if got := arrival(int64(i), 4, false); got != time.Duration(i)*250*time.Millisecond {
			t.Errorf("steady arrival %d = %s", i, got)
		}
	}
}

func TestRunDropsAndTimeouts(t *testing.T) {
	var active, maximum atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remaining := active.Add(1)
		for peak := maximum.Load(); remaining > peak && !maximum.CompareAndSwap(peak, remaining); peak = maximum.Load() {
		}
		defer active.Add(-1)
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer server.Close()
	o := Options{URL: server.URL, Rate: 40, Concurrency: 2, Duration: 400 * time.Millisecond, Timeout: 150 * time.Millisecond}
	r, err := Run(t.Context(), o, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Scheduled != 16 || r.Scheduled != r.Started+r.DroppedCapacity+r.DroppedScheduler ||
		r.Started != r.Completed || r.Completed != r.Failed || r.TimedOut != r.Failed ||
		r.TimedOut == 0 || r.DroppedCapacity == 0 || r.PeakInFlight != o.Concurrency ||
		r.OfferedRPS != 40 || r.AchievedRPS != 0 || r.ErrorRate != 1 || r.UnservedRate != 1 || r.SuccessLatency.P95 != 0 {
		t.Fatalf("unexpected overload result: %+v", r)
	}
	// Server cancellation can lag transport cancellation, so the strict cap is measured on the client.
	if maximum.Load() == 0 {
		t.Fatal("no request reached the server")
	}
}

func TestWarmupMeasurementAndExports(t *testing.T) {
	var measured atomic.Bool
	var warmups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !measured.Load() {
			warmups.Add(1)
			http.Error(w, "warm-up failure", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Backend-ID", "backend-1")
		w.Write([]byte("payload"))
	}))
	defer server.Close()
	o := Options{URL: server.URL, Rate: 10, Concurrency: 2, Duration: 250 * time.Millisecond, Warmup: 150 * time.Millisecond, Timeout: time.Second}
	r, err := Run(t.Context(), o, Hooks{Measure: func(time.Time) { measured.Store(true) }})
	if err != nil {
		t.Fatal(err)
	}
	if warmups.Load() == 0 || r.Scheduled != 3 || r.Succeeded == 0 || r.Failed != 0 ||
		r.Backends["backend-1"] != r.Succeeded || r.SuccessLatency.P95 <= 0 || r.AchievedRPS <= 0 {
		t.Fatalf("warm-up count %d, result %+v", warmups.Load(), r)
	}
	var out bytes.Buffer
	if err := WriteJSON(&out, r); err != nil || !json.Valid(out.Bytes()) {
		t.Fatalf("invalid JSON %s: %v", &out, err)
	}
	out.Reset()
	if err := WriteCSV(&out, []Result{r}, nil); err != nil {
		t.Fatal(err)
	}
	if rows, err := csv.NewReader(&out).ReadAll(); err != nil || len(rows) != 2 || rows[0][0] != "url" || rows[1][0] != o.URL {
		t.Fatalf("invalid CSV: %v %v", rows, err)
	}
}

func TestRejectionIdentification(t *testing.T) {
	for _, backend := range []string{"", "backend-1"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Backend-ID", backend)
			http.Error(w, "no backend available", http.StatusServiceUnavailable)
		}))
		sample := exchange(t.Context(), server.Client(), server.URL)
		server.Close()
		if !sample.Failed || sample.Rejected != (backend == "") {
			t.Errorf("unexpected sample for %q: %+v", backend, sample)
		}
	}
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	o := Options{URL: server.URL, Rate: 10, Concurrency: 2, Duration: 5 * time.Second, Timeout: time.Second}
	r, err := Run(ctx, o, Hooks{})
	if !errors.Is(err, context.Canceled) || r.Started != r.Completed || r.Completed == 0 {
		t.Fatalf("unexpected canceled run: %+v %v", r, err)
	}
}
