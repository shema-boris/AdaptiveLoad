package balancer

import "sync"

// RoundRobin selects an index in a fixed list.
type RoundRobin struct {
	mu   sync.Mutex
	next int
	size int
}

func New(size int) *RoundRobin {
	return &RoundRobin{size: size}
}

func (rr *RoundRobin) Next() (int, bool) {
	return rr.NextEligible(func(int) bool { return true })
}

// NextEligible advances the cursor to the next eligible backend.
func (rr *RoundRobin) NextEligible(eligible func(int) bool) (int, bool) {
	if rr.size <= 0 {
		return 0, false
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	for range rr.size {
		index := rr.next
		rr.next = (index + 1) % rr.size
		if eligible(index) {
			return index, true
		}
	}
	return 0, false
}
