// Package ring provides the bounded in-memory queue between the UDP readers and
// the Postgres writer. Under pressure it evicts the oldest packet so ingest
// never blocks on storage.
package ring

import "sync"

// Ring is a thread-safe fixed-capacity FIFO. Push overwrites the oldest item
// when full; it never grows and never blocks on the consumer.
type Ring[T any] struct {
	mu      sync.Mutex
	buf     []T
	head    int
	size    int
	dropped uint64
}

func New[T any](capacity int) *Ring[T] {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring[T]{buf: make([]T, capacity)}
}

// Push appends v. It reports whether the oldest packet had to be evicted.
func (r *Ring[T]) Push(v T) (dropped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size == len(r.buf) {
		r.buf[r.head] = v
		r.head = (r.head + 1) % len(r.buf)
		r.dropped++
		return true
	}
	r.buf[(r.head+r.size)%len(r.buf)] = v
	r.size++
	return false
}

// PopN removes and returns up to max items, oldest first.
func (r *Ring[T]) PopN(max int) []T {
	r.mu.Lock()
	defer r.mu.Unlock()
	if max <= 0 || r.size == 0 {
		return nil
	}
	n := max
	if n > r.size {
		n = r.size
	}
	out := make([]T, n)
	for i := 0; i < n; i++ {
		out[i] = r.buf[r.head]
		var zero T
		r.buf[r.head] = zero // release references before the slot is reused
		r.head = (r.head + 1) % len(r.buf)
	}
	r.size -= n
	if r.size == 0 {
		r.head = 0
	}
	return out
}

func (r *Ring[T]) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.size
}

func (r *Ring[T]) Capacity() int {
	return len(r.buf)
}

func (r *Ring[T]) Dropped() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}
