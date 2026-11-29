package loadgen

import (
	"math"
	"math/bits"
	"time"
)

// Histogram keeps sixteen logarithmic subdivisions per power of two.
// Buckets return an upper bound in microseconds.
type Histogram struct {
	buckets [64 * 16]uint64
	count   uint64
}

func (h *Histogram) Record(d time.Duration) {
	us := uint64(max(1, (d-1)/time.Microsecond+1))
	power := bits.Len64(us) - 1
	base := uint64(1) << power
	part := (us - base) * 16 / base
	h.buckets[power*16+int(part)]++
	h.count++
}

func (h *Histogram) Quantile(q float64) float64 {
	if h.count == 0 {
		return 0
	}
	rank := uint64(math.Ceil(q * float64(h.count)))
	for index, count := range h.buckets {
		if count != 0 && rank <= count {
			base := uint64(1) << (index / 16)
			upper := base + (base*uint64(index%16+1)+15)/16 - 1
			return float64(upper) / 1000
		}
		rank -= count
	}
	return 0
}

type Percentiles struct {
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
	P99 float64 `json:"p99_ms"`
}

func (h *Histogram) percentiles() Percentiles {
	return Percentiles{P50: h.Quantile(0.5), P95: h.Quantile(0.95), P99: h.Quantile(0.99)}
}
