package benchsuite

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/loadgen"
)

func writeResults(dir string, trials []trial) error {
	if err := writeFile(dir, "trials.json", func(w io.Writer) error { return loadgen.WriteJSON(w, trials) }); err != nil {
		return err
	}
	if err := writeFile(dir, "trials.csv", func(w io.Writer) error {
		results := make([]loadgen.Result, 0, len(trials))
		labels := make([][]string, 0, len(trials))
		for _, t := range trials {
			results = append(results, t.Load)
			labels = append(labels, []string{t.Scenario, t.Strategy, strconv.Itoa(t.Repetition), strconv.Itoa(t.Order), t.ConfigFile})
		}
		return loadgen.WriteCSV(w, results, labels, "scenario", "strategy", "repetition", "strategy_order", "proxy_config")
	}); err != nil {
		return err
	}
	if err := writeFile(dir, "faults.csv", func(w io.Writer) error { return writeFaults(w, trials) }); err != nil {
		return err
	}
	return writeFile(dir, "report.md", func(w io.Writer) error {
		_, err := io.WriteString(w, report(trials))
		return err
	})
}

func writeFaults(w io.Writer, trials []trial) error {
	writer := csv.NewWriter(w)
	if err := writer.Write([]string{"scenario", "strategy", "repetition", "injected_utc", "first_client_failure_utc", "health_down_observed_utc",
		"circuit_opened_utc", "last_assignment_before_exclusion_utc", "restored_utc", "health_up_observed_utc",
		"resumed_traffic_observed_utc", "first_recovered_success_utc", "detection_ms", "convergence_ms", "resume_ms",
		"errors_before_detection", "no_backend_rejections"}); err != nil {
		return err
	}
	for _, t := range trials {
		f := t.Fault
		if f == nil {
			continue
		}
		row := []string{t.Scenario, t.Strategy, strconv.Itoa(t.Repetition)}
		for _, ts := range []*time.Time{f.Injected, f.FirstClientFailure, f.HealthDownObserved, f.CircuitOpened,
			f.LastBeforeExclusion, f.Restored, f.HealthUpObserved, f.ResumedObserved, f.FirstRecoveredSuccess} {
			value := ""
			if ts != nil {
				value = ts.UTC().Format(time.RFC3339Nano)
			}
			row = append(row, value)
		}
		for _, value := range []*float64{f.DetectionMS, f.ConvergenceMS, f.ResumeMS} {
			field := ""
			if value != nil {
				field = strconv.FormatFloat(*value, 'f', 3, 64)
			}
			row = append(row, field)
		}
		row = append(row, strconv.FormatUint(f.ErrorsBeforeDetection, 10), strconv.FormatUint(f.NoBackendRejections, 10))
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

type summary struct {
	n                       int
	mean, squaredDeviations float64
}

func (s *summary) add(value float64) {
	s.n++
	delta := value - s.mean
	s.mean += delta / float64(s.n)
	s.squaredDeviations += delta * (value - s.mean)
}

func (s *summary) addOptional(value *float64) {
	if value != nil {
		s.add(*value)
	}
}

func (s summary) format() string {
	if s.n == 0 {
		return "—"
	}
	sd := 0.0
	if s.n > 1 {
		sd = math.Sqrt(s.squaredDeviations / float64(s.n-1))
	}
	return fmt.Sprintf("%.2f ± %.2f", s.mean, sd)
}

func report(trials []trial) string {
	var w strings.Builder
	fmt.Fprint(&w, "# AdaptiveLoad Phase 4 benchmark results\n\n")
	fmt.Fprintf(&w, "%d completed trials. Machine details and settings are in `environment.json`. Exact proxy configurations, per-trial counts, and fault timestamps accompany this report.\n\n", len(trials))
	fmt.Fprint(&w, "## Strategy comparison\n\n")
	fmt.Fprint(&w, "Values are means ± sample standard deviations across trials. P50, P95, and P99 are per-trial successful-response latency estimates in milliseconds. Trials with no successes contribute to throughput and errors only. P95 improvement is `100 × (round-robin mean − strategy mean) / round-robin mean`. Positive values indicate a lower P95. Compare error and unserved rates alongside latency.\n\n")
	fmt.Fprintln(&w, "| Workload | Strategy | Trials | Offered req/s | Achieved req/s | P50 ms | P95 ms | P99 ms | Error % | Unserved % | P95 improvement |")
	fmt.Fprintln(&w, "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, scenario := range workloads {
		var reference summary
		for _, strategy := range strategies {
			var offered, throughput, p50, p95, p99, errors, unserved summary
			for _, t := range trials {
				if t.Scenario != scenario.Name || t.Strategy != strategy {
					continue
				}
				r := t.Load
				offered.add(r.OfferedRPS)
				throughput.add(r.AchievedRPS)
				if r.Succeeded != 0 {
					p50.add(r.SuccessLatency.P50)
					p95.add(r.SuccessLatency.P95)
					p99.add(r.SuccessLatency.P99)
				}
				if r.Completed > 0 {
					errors.add(100 * r.ErrorRate)
				}
				unserved.add(100 * r.UnservedRate)
			}
			if offered.n == 0 {
				continue
			}
			if strategy == strategies[0] {
				reference = p95
			}
			change := "—"
			if p95.n != 0 && reference.mean > 0 {
				change = fmt.Sprintf("%+.2f%%", 100*(reference.mean-p95.mean)/reference.mean)
			}
			fmt.Fprintf(&w, "| %s | %s | %d | %s | %s | %s | %s | %s | %s | %s | %s |\n",
				scenario.Name, strategy, offered.n, offered.format(), throughput.format(), p50.format(), p95.format(), p99.format(),
				errors.format(), unserved.format(), change)
		}
	}
	fmt.Fprint(&w, "\n## Fault observations\n\n")
	fmt.Fprint(&w, "Detection is elapsed time to observed active-health exclusion. Convergence is elapsed time to the last routing assignment before exclusion, or zero when the last assignment preceded injection. Routing can stop assigning traffic before active probes detect the failure. Resumption is measured from restoration to the first observer snapshot showing a new assignment. A dash means no observation.\n\n")
	fmt.Fprintln(&w, "| Workload | Strategy | First client failure ms (n) | Detection ms (n) | Convergence ms (n) | Resumption ms (n) | Errors before detection | No-backend rejections |")
	fmt.Fprintln(&w, "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, scenario := range workloads {
		if scenario.Fault == "" {
			continue
		}
		for _, strategy := range strategies {
			var first, detection, convergence, resume summary
			var failures, rejected uint64
			for _, t := range trials {
				if t.Scenario != scenario.Name || t.Strategy != strategy || t.Fault == nil {
					continue
				}
				f := t.Fault
				first.addOptional(elapsedMS(f.Injected, f.FirstClientFailure))
				detection.addOptional(f.DetectionMS)
				convergence.addOptional(f.ConvergenceMS)
				resume.addOptional(f.ResumeMS)
				failures += f.ErrorsBeforeDetection
				rejected += f.NoBackendRejections
			}
			fmt.Fprintf(&w, "| %s | %s | %s (%d) | %s (%d) | %s (%d) | %s (%d) | %d | %d |\n",
				scenario.Name, strategy, first.format(), first.n, detection.format(), detection.n,
				convergence.format(), convergence.n, resume.format(), resume.n, failures, rejected)
		}
	}
	fmt.Fprint(&w, "\n## Limits\n\nThe generator, proxy, and mocks share a local host. Loopback traffic and synthetic mock work do not represent a distributed deployment. The generator and proxy share a Go runtime. OS timer jitter and scheduling pressure can drop offered arrivals or delay fault observations. Latency buckets are approximate. Latencies exclude unsent arrivals, and successful-response P95 can improve when slower requests fail. These trials cover the configured load and timings only.\n")
	return w.String()
}
