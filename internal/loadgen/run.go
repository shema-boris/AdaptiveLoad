// Package loadgen schedules open-loop HTTP requests and summarizes their results.
package loadgen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Options struct {
	URL         string        `json:"url"`
	Rate        int           `json:"rate_rps"`
	Concurrency int           `json:"concurrency"`
	Duration    time.Duration `json:"duration_ns"`
	Warmup      time.Duration `json:"warmup_ns"`
	Timeout     time.Duration `json:"timeout_ns"`
	Burst       bool          `json:"burst"`
}

func (o Options) Validate() error {
	u, err := url.Parse(o.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("url must be an absolute HTTP(S) URL without credentials or fragment")
	}
	if o.Rate < 1 || o.Rate > 100000 || o.Concurrency < 1 || o.Concurrency > 10000 {
		return fmt.Errorf("rate must be in 1..100000 and concurrency in 1..10000")
	}
	if o.Duration <= 0 || o.Duration > 24*time.Hour || o.Warmup < 0 || o.Warmup > 24*time.Hour ||
		o.Timeout <= 0 || o.Timeout > time.Hour {
		return fmt.Errorf("duration and warmup must be within 24h, with positive duration and timeout in (0, 1h]")
	}
	return nil
}

type Sample struct {
	Started, Ended time.Time
	Status         int
	Backend        string
	Failed         bool
	TimedOut       bool
	Rejected       bool
}

type Result struct {
	Options               Options           `json:"options"`
	StartedAt             time.Time         `json:"started_at"`
	Scheduled             uint64            `json:"scheduled"`
	Started               uint64            `json:"started"`
	Completed             uint64            `json:"completed"`
	Succeeded             uint64            `json:"succeeded"`
	Failed                uint64            `json:"failed"`
	TimedOut              uint64            `json:"timed_out"`
	Rejected              uint64            `json:"no_backend_rejections"`
	DroppedCapacity       uint64            `json:"dropped_capacity"`
	DroppedScheduler      uint64            `json:"dropped_scheduler"`
	PeakInFlight          int               `json:"peak_in_flight"`
	OfferedRPS            float64           `json:"offered_rps"`
	AchievedRPS           float64           `json:"achieved_success_rps"`
	SuccessInWindow       uint64            `json:"success_in_window"`
	ErrorRate             float64           `json:"error_rate"`
	UnservedRate          float64           `json:"unserved_rate"`
	Latency               Percentiles       `json:"latency_all"`
	SuccessLatency        Percentiles       `json:"latency_success"`
	Backends              map[string]uint64 `json:"backend_responses"`
	OtherBackendResponses uint64            `json:"other_backend_responses"`
}

type Hooks struct {
	// Measure runs once immediately before measurement and supplies its time origin.
	Measure func(time.Time)
	// Complete receives measured samples serially. Keep it nonblocking.
	Complete func(Sample)
}

func Run(ctx context.Context, options Options, hooks Hooks) (Result, error) {
	if err := options.Validate(); err != nil {
		return Result{}, err
	}
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: options.Timeout}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        options.Concurrency,
		MaxIdleConnsPerHost: options.Concurrency,
		MaxConnsPerHost:     options.Concurrency,
		IdleConnTimeout:     30 * time.Second,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   options.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if options.Warmup > 0 {
		runWindow(ctx, client, options, options.Warmup, Hooks{})
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result := runWindow(ctx, client, options, options.Duration, hooks)
	return result, ctx.Err()
}

// In burst mode all arrivals for each second occur in its first half.
func arrival(index int64, rate int, burst bool) time.Duration {
	perSecond := int64(rate)
	interval := time.Second
	if burst {
		interval /= 2
	}
	return time.Duration(index/perSecond)*time.Second + time.Duration(index%perSecond)*interval/time.Duration(rate)
}

func runWindow(ctx context.Context, client *http.Client, options Options, duration time.Duration, hooks Hooks) Result {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var all, successful Histogram
	inFlight := 0
	result := Result{Options: options, StartedAt: time.Now(), Backends: make(map[string]uint64)}
	end := result.StartedAt.Add(duration)
	if hooks.Measure != nil {
		hooks.Measure(result.StartedAt)
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	slotWidth := time.Second / time.Duration(options.Rate)
	if options.Burst {
		slotWidth /= 2
	}
	for index := int64(0); ; index++ {
		offset := arrival(index, options.Rate, options.Burst)
		if offset >= duration || ctx.Err() != nil {
			break
		}
		due := result.StartedAt.Add(offset)
		if wait := time.Until(due); wait > 0 && !waitTimer(ctx, timer, wait) {
			break
		}
		result.Scheduled++
		if now := time.Now(); !now.Before(end) || now.Sub(due) >= slotWidth {
			result.DroppedScheduler++
			continue
		}
		mu.Lock()
		if inFlight < options.Concurrency {
			inFlight++
			result.Started++
			result.PeakInFlight = max(result.PeakInFlight, inFlight)
			wg.Go(func() {
				sample := exchange(ctx, client, options.URL)
				mu.Lock()
				defer mu.Unlock()
				inFlight--
				result.Completed++
				elapsed := sample.Ended.Sub(sample.Started)
				all.Record(elapsed)
				if sample.Backend != "" {
					if _, known := result.Backends[sample.Backend]; known || len(result.Backends) < 64 {
						result.Backends[sample.Backend]++
					} else {
						result.OtherBackendResponses++
					}
				}
				if sample.Failed {
					result.Failed++
				} else {
					result.Succeeded++
					successful.Record(elapsed)
					if sample.Ended.Before(end) {
						result.SuccessInWindow++
					}
				}
				if sample.TimedOut {
					result.TimedOut++
				}
				if sample.Rejected {
					result.Rejected++
				}
				if hooks.Complete != nil {
					hooks.Complete(sample)
				}
			})
		} else {
			result.DroppedCapacity++
		}
		mu.Unlock()
	}
	if remaining := time.Until(end); remaining > 0 && ctx.Err() == nil {
		waitTimer(ctx, timer, remaining)
	}
	wg.Wait()
	result.Latency, result.SuccessLatency = all.percentiles(), successful.percentiles()
	result.OfferedRPS = float64(result.Scheduled) / duration.Seconds()
	result.AchievedRPS = float64(result.SuccessInWindow) / duration.Seconds()
	if result.Completed > 0 {
		result.ErrorRate = float64(result.Failed) / float64(result.Completed)
	}
	if result.Scheduled > 0 {
		result.UnservedRate = float64(result.Scheduled-result.Succeeded) / float64(result.Scheduled)
	}
	return result
}

func waitTimer(ctx context.Context, timer *time.Timer, d time.Duration) bool {
	timer.Reset(d)
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		timer.Stop()
		return false
	}
}

func exchange(ctx context.Context, client *http.Client, endpoint string) Sample {
	s := Sample{Started: time.Now()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err == nil {
		var resp *http.Response
		resp, err = client.Do(req)
		if err == nil {
			s.Status, s.Backend = resp.StatusCode, resp.Header.Get("X-Backend-ID")
			if s.Status == http.StatusServiceUnavailable && s.Backend == "" {
				var prefix []byte
				prefix, err = io.ReadAll(io.LimitReader(resp.Body, 64))
				s.Rejected = err == nil && strings.TrimSpace(string(prefix)) == "no backend available"
			}
			if err == nil {
				_, err = io.Copy(io.Discard, resp.Body)
			}
			resp.Body.Close()
		}
	}
	s.Ended = time.Now()
	s.Failed = err != nil || s.Status < 200 || s.Status >= 300
	var timeout net.Error
	s.TimedOut = errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
	return s
}
