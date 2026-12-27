package ring

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestRingEvictsOldestWhenFull(t *testing.T) {
	r := New[int](3)
	if r.Capacity() != 3 {
		t.Fatalf("capacity = %d", r.Capacity())
	}
	for i := 1; i <= 3; i++ {
		if r.Push(i) {
			t.Fatalf("unexpected drop on push %d", i)
		}
	}
	if !r.Push(4) {
		t.Fatal("expected oldest item to be evicted on fourth push")
	}
	if !r.Push(5) {
		t.Fatal("expected oldest item to be evicted on fifth push")
	}
	if r.Len() != 3 || r.Dropped() != 2 {
		t.Fatalf("len=%d dropped=%d, want 3 and 2", r.Len(), r.Dropped())
	}
	got := r.PopN(2)
	if len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Fatalf("PopN(2) = %v, want [3 4] (oldest surviving first)", got)
	}
	got = r.PopN(10)
	if len(got) != 1 || got[0] != 5 {
		t.Fatalf("remaining = %v, want [5]", got)
	}
	if r.PopN(1) != nil || r.Len() != 0 {
		t.Fatal("ring should be empty")
	}
	if r.Push(6) {
		t.Fatal("push into emptied ring should not drop")
	}
	if got := r.PopN(1); len(got) != 1 || got[0] != 6 {
		t.Fatalf("after reset got %v, want [6]", got)
	}
}

func TestRingWrapAroundOrder(t *testing.T) {
	r := New[string](4)
	r.Push("a")
	r.Push("b")
	if got := r.PopN(1); got[0] != "a" {
		t.Fatalf("got %v", got)
	}
	r.Push("c")
	r.Push("d")
	r.Push("e") // head is no longer zero; buffer wraps
	if got := r.PopN(10); len(got) != 4 || got[0] != "b" || got[1] != "c" || got[2] != "d" || got[3] != "e" {
		t.Fatalf("wrapped order = %v, want [b c d e]", got)
	}
}

func TestRingZeroCapacityBecomesOne(t *testing.T) {
	r := New[int](0)
	if r.Capacity() != 1 {
		t.Fatalf("capacity = %d, want 1", r.Capacity())
	}
	r.Push(1)
	if !r.Push(2) {
		t.Fatal("second push should evict the first")
	}
	if got := r.PopN(5); len(got) != 1 || got[0] != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestRingConcurrentPushPopConservesAccounting(t *testing.T) {
	const (
		capacity = 128
		pushes   = 4000
		workers  = 4
	)
	r := New[int](capacity)
	var popped atomic.Int64
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < pushes/workers; i++ {
				r.Push(worker*10000 + i)
				if i%17 == 0 {
					popped.Add(int64(len(r.PopN(3))))
				}
			}
		}(w)
	}
	for c := 0; c < 2; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				popped.Add(int64(len(r.PopN(7))))
			}
		}()
	}
	wg.Wait()
	popped.Add(int64(len(r.PopN(capacity))))

	if got := popped.Load() + int64(r.Dropped()) + int64(r.Len()); got != pushes {
		t.Fatalf("accounting mismatch: popped+dropped+len = %d, want %d", got, pushes)
	}
	if r.Len() > capacity || r.Capacity() != capacity {
		t.Fatalf("ring exceeded capacity: len=%d cap=%d", r.Len(), r.Capacity())
	}
}
