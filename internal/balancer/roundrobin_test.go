package balancer

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestNext(t *testing.T) {
	rr := New(3)
	for i, want := range []int{0, 1, 2, 0, 1, 2} {
		if got, ok := rr.Next(); !ok || got != want {
			t.Fatalf("selection %d = (%d, %t), want %d", i, got, ok, want)
		}
	}
	if _, ok := New(0).Next(); ok {
		t.Fatal("empty round robin returned a backend")
	}
}

func TestConcurrentNext(t *testing.T) {
	var counts [3]atomic.Int32
	rr := New(len(counts))
	var wg sync.WaitGroup
	for range 300 {
		wg.Go(func() {
			index, ok := rr.Next()
			if !ok || index < 0 || index >= len(counts) {
				t.Errorf("invalid selection (%d, %t)", index, ok)
				return
			}
			counts[index].Add(1)
		})
	}
	wg.Wait()
	for i := range counts {
		if got := counts[i].Load(); got != 100 {
			t.Errorf("backend %d got %d selections, want 100", i, got)
		}
	}
}
