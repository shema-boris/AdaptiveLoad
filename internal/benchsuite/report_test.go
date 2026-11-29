package benchsuite

import (
	"strings"
	"testing"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/loadgen"
)

func TestReportRelativeP95AndVariability(t *testing.T) {
	var trials []trial
	for i, p95 := range []float64{9, 11, 7, 9} {
		trials = append(trials, trial{
			Scenario: "equal", Strategy: strategies[i/2],
			Load: loadgen.Result{Succeeded: 1, SuccessLatency: loadgen.Percentiles{P95: p95}},
		})
	}
	got := report(trials)
	for _, text := range []string{"10.00 ± 1.41", "8.00 ± 1.41", "+20.00%"} {
		if !strings.Contains(got, text) {
			t.Errorf("report lacks %q", text)
		}
	}
}

func TestFaultDurations(t *testing.T) {
	now := time.Now()
	before := now.Add(-time.Millisecond)
	detected := now.Add(150 * time.Millisecond)
	f := faultObserver{result: faultResult{Injected: &now, HealthDownObserved: &detected, LastBeforeExclusion: &before}}
	f.complete(loadgen.Sample{Ended: now.Add(time.Millisecond), Failed: true})
	f.complete(loadgen.Sample{Ended: now.Add(2 * time.Millisecond), Failed: true, Rejected: true})
	f.complete(loadgen.Sample{Ended: now.Add(time.Second), Failed: true})
	r := f.finish()
	if r.DetectionMS == nil || *r.DetectionMS != 150 || r.ConvergenceMS == nil || *r.ConvergenceMS != 0 ||
		r.FirstClientFailure == nil || !r.FirstClientFailure.Equal(now.Add(time.Millisecond)) ||
		r.ResumeMS != nil || r.ErrorsBeforeDetection != 1 || r.NoBackendRejections != 1 {
		t.Fatalf("unexpected fault result: %+v", r)
	}
}
