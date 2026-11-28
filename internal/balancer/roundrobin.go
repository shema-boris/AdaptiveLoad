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
	if rr.size <= 0 {
		return 0, false
	}
	rr.mu.Lock()
	index := rr.next
	rr.next = (index + 1) % rr.size
	rr.mu.Unlock()
	return index, true
}
