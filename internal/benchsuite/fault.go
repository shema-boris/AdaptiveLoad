package benchsuite

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/loadgen"
	"github.com/shema-boris/AdaptiveLoad/internal/proxy"
)

type faultResult struct {
	Kind                  string     `json:"kind"`
	Injected              *time.Time `json:"injected_at"`
	FirstClientFailure    *time.Time `json:"first_client_failure_at"`
	HealthDownObserved    *time.Time `json:"health_down_observed_at"`
	CircuitOpened         *time.Time `json:"circuit_opened_at"`
	LastBeforeExclusion   *time.Time `json:"last_assignment_before_exclusion_at"`
	Restored              *time.Time `json:"restored_at"`
	HealthUpObserved      *time.Time `json:"health_up_observed_at"`
	ResumedObserved       *time.Time `json:"resumed_traffic_observed_at"`
	FirstRecoveredSuccess *time.Time `json:"first_recovered_success_at"`
	ErrorsBeforeDetection uint64     `json:"errors_before_detection"`
	NoBackendRejections   uint64     `json:"no_backend_rejections_during_fault"`
	DetectionMS           *float64   `json:"detection_ms"`
	ConvergenceMS         *float64   `json:"convergence_ms"`
	ResumeMS              *float64   `json:"resume_ms"`
}

type faultObserver struct {
	mu      sync.Mutex
	result  faultResult
	mock    *child
	path    string
	handler *proxy.Handler
	done    chan struct{}
	err     error
}

func newFault(kind string, mock *child, path string, h *proxy.Handler) *faultObserver {
	if kind == "" {
		return nil
	}
	return &faultObserver{result: faultResult{Kind: kind}, mock: mock, path: path, handler: h}
}

func (f *faultObserver) start(ctx context.Context, start time.Time, duration time.Duration) {
	f.done = make(chan struct{})
	go func() {
		defer close(f.done)
		inject := time.NewTimer(time.Until(start.Add(duration / 4)))
		defer inject.Stop()
		select {
		case <-ctx.Done():
			return
		case <-inject.C:
		}
		f.mu.Lock()
		now := time.Now()
		f.result.Injected = &now
		f.mu.Unlock()
		if f.result.Kind == "terminate" {
			if f.err = f.mock.process.Kill(); f.err != nil {
				return
			}
		} else if f.err = writeStatus(f.path, "503\n"); f.err != nil {
			return
		}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		restoreAt := start.Add(duration * 55 / 100)
		for {
			f.observe()
			if f.result.Kind == "degrade_restore" && f.result.Restored == nil && !time.Now().Before(restoreAt) {
				f.mu.Lock()
				f.err = writeStatus(f.path, "200\n")
				now := time.Now()
				f.result.Restored = &now
				f.mu.Unlock()
				if f.err != nil {
					return
				}
			}
			select {
			case <-ctx.Done():
				f.observe()
				return
			case <-ticker.C:
			}
		}
	}()
}

func writeStatus(path, value string) error {
	tmp := path + ".next"
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, []byte(value), 0600); err != nil {
		return err
	}
	var err error
	for range 5 {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(2 * time.Millisecond)
	}
	return err
}

func (f *faultObserver) observe() {
	b := f.handler.Snapshot().Backends[2]
	now := time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	r := &f.result
	if !b.Healthy && r.HealthDownObserved == nil {
		r.HealthDownObserved = &now
	}
	if b.Circuit == balancer.Open && r.CircuitOpened == nil && !b.LastTransition.Before(*r.Injected) {
		r.CircuitOpened = &b.LastTransition
	}
	if r.Restored == nil {
		if !b.LastSelected.IsZero() {
			r.LastBeforeExclusion = &b.LastSelected
		}
		return
	}
	if r.HealthDownObserved != nil && b.Healthy && r.HealthUpObserved == nil {
		r.HealthUpObserved = &now
	}
	if b.LastSelected.After(*r.Restored) && r.ResumedObserved == nil {
		r.ResumedObserved = &now
	}
}

func (f *faultObserver) complete(sample loadgen.Sample) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := &f.result
	if r.Injected == nil || sample.Ended.Before(*r.Injected) {
		return
	}
	if sample.Failed && (r.FirstClientFailure == nil || sample.Ended.Before(*r.FirstClientFailure)) {
		r.FirstClientFailure = &sample.Ended
	}
	if r.Restored == nil || sample.Ended.Before(*r.Restored) {
		if sample.Rejected {
			r.NoBackendRejections++
		} else if sample.Failed && (r.HealthDownObserved == nil || sample.Ended.Before(*r.HealthDownObserved)) {
			r.ErrorsBeforeDetection++
		}
	}
	if r.Restored != nil && !sample.Started.Before(*r.Restored) && !sample.Failed && sample.Backend == "backend-3" &&
		(r.FirstRecoveredSuccess == nil || sample.Ended.Before(*r.FirstRecoveredSuccess)) {
		r.FirstRecoveredSuccess = &sample.Ended
	}
}

func (f *faultObserver) finish() *faultResult {
	if f.done != nil {
		<-f.done
	}
	r := &f.result
	r.DetectionMS = elapsedMS(r.Injected, r.HealthDownObserved)
	if r.HealthDownObserved != nil || r.CircuitOpened != nil {
		r.ConvergenceMS = elapsedMS(r.Injected, r.LastBeforeExclusion)
	} else {
		r.LastBeforeExclusion = nil
	}
	r.ResumeMS = elapsedMS(r.Restored, r.ResumedObserved)
	return r
}

func elapsedMS(start, end *time.Time) *float64 {
	if start == nil || end == nil {
		return nil
	}
	ms := float64(max(0, end.Sub(*start))) / float64(time.Millisecond)
	return &ms
}
