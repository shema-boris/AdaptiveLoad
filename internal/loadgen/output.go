package loadgen

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"
	"time"
)

func WriteJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func WriteCSV(w io.Writer, results []Result, labels [][]string, columns ...string) error {
	writer := csv.NewWriter(w)
	header := append(append([]string(nil), columns...), "url", "start_utc", "rate_rps", "concurrency", "duration_ns", "warmup_ns", "timeout_ns", "burst",
		"scheduled", "started", "completed", "succeeded", "failed", "timed_out", "no_backend_rejections", "dropped_capacity",
		"dropped_scheduler", "peak_in_flight", "offered_rps", "achieved_success_rps", "success_in_window", "error_rate", "unserved_rate",
		"p50_ms", "p95_ms", "p99_ms", "success_p50_ms", "success_p95_ms", "success_p99_ms")
	if err := writer.Write(header); err != nil {
		return err
	}
	for i, r := range results {
		var row []string
		if len(columns) > 0 {
			row = append(row, labels[i]...)
		}
		o := r.Options
		row = append(row, o.URL, r.StartedAt.UTC().Format(time.RFC3339Nano), strconv.Itoa(o.Rate), strconv.Itoa(o.Concurrency),
			strconv.FormatInt(int64(o.Duration), 10), strconv.FormatInt(int64(o.Warmup), 10), strconv.FormatInt(int64(o.Timeout), 10), strconv.FormatBool(o.Burst))
		for _, n := range []uint64{r.Scheduled, r.Started, r.Completed, r.Succeeded, r.Failed, r.TimedOut, r.Rejected, r.DroppedCapacity, r.DroppedScheduler} {
			row = append(row, strconv.FormatUint(n, 10))
		}
		row = append(row, strconv.Itoa(r.PeakInFlight), number(r.OfferedRPS), number(r.AchievedRPS), strconv.FormatUint(r.SuccessInWindow, 10))
		for _, x := range []float64{r.ErrorRate, r.UnservedRate, r.Latency.P50, r.Latency.P95, r.Latency.P99, r.SuccessLatency.P50, r.SuccessLatency.P95, r.SuccessLatency.P99} {
			row = append(row, number(x))
		}
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func number(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}
