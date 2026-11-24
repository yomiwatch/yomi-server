package httpapi

import (
	"context"
	"sync"
	"time"
)

// Free space of the transcode folder in GET /status is at most this old.
const freeSpaceTTL = 30 * time.Second

// refreshed is a value GET /status shows that costs too much to get on
// every poll (a query over all items, statfs on a folder that may sit on a
// sleeping disk). get answers from the cache and, once the value is older
// than its TTL, gets it again in the background; at most one background
// fetch runs at a time. checkedAt is when the value was last got.
//
// invalidate says the value changed (a scan added titles): the cached one
// no longer counts as known, so the next get with waitFirst waits for a
// fetch that started after the change instead of answering with the old
// value until the TTL has passed.
type refreshed[T any] struct {
	mu        sync.Mutex
	val       T
	checkedAt time.Time
	known     bool
	valGen    uint64  // gen when the fetch that got val started
	gen       uint64  // bumped by invalidate
	running   *flight // the latest fetch, while it runs
	lastErr   error   // of the last fetch
}

// flight is one fetch; done is closed when it ends.
type flight struct {
	gen  uint64
	done chan struct{}
}

// invalidate marks the cached value as out of date; see refreshed.
func (r *refreshed[T]) invalidate() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gen++
}

// current reports whether there is a value from after the last
// invalidate; r.mu is locked.
func (r *refreshed[T]) current() bool {
	return r.known && r.valGen == r.gen
}

// get returns the cached value and whether there is one. A missing or
// stale value is fetched with fetch in the background (detached from the
// request); with waitFirst a missing or invalidated value is fetched right
// away instead, so the answer is not empty or out of date, and polls
// arriving meanwhile wait for that one fetch (single flight). A failed
// fetch keeps the old value; it is retried after ttl, or by the next poll
// while the value is missing or invalidated.
func get[T any](a *API, r *refreshed[T], ctx context.Context, ttl time.Duration, waitFirst bool,
	fetch func(ctx context.Context) (T, error)) (T, bool, error) {
	r.mu.Lock()
	if waitFirst && !r.current() {
		if f := r.running; f != nil && f.gen == r.gen { // follow the fetch that runs
			r.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				var zero T
				return zero, false, ctx.Err()
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.val, r.known, r.lastErr
		}
		f := r.start()
		r.mu.Unlock()
		// Not cancelled with this request: others may wait for it.
		v, err := fetch(context.WithoutCancel(ctx))
		r.mu.Lock()
		defer r.mu.Unlock()
		r.finish(f, a.now(), v, err)
		return r.val, r.known, err
	}
	v, known := r.val, r.known
	if (!known || a.now().Sub(r.checkedAt) >= ttl) && r.running == nil {
		f := r.start()
		a.background(func(ctx context.Context) {
			nv, err := fetch(ctx)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.finish(f, a.now(), nv, err)
			if err != nil {
				a.log.Warn("refreshing a status value failed", "err", err)
			}
		})
	}
	r.mu.Unlock()
	return v, known, nil
}

// start starts a fetch as the running one; r.mu is locked.
func (r *refreshed[T]) start() *flight {
	f := &flight{gen: r.gen, done: make(chan struct{})}
	r.running = f
	return f
}

// finish stores the outcome of fetch f; r.mu is locked. A value from
// before a newer one (an older fetch that ends last) is dropped.
func (r *refreshed[T]) finish(f *flight, now time.Time, v T, err error) {
	if r.running == f {
		r.running = nil
	}
	if !r.known || f.gen >= r.valGen {
		r.checkedAt, r.lastErr = now, err
		if err == nil {
			r.val, r.known, r.valGen = v, true, f.gen
		}
	}
	close(f.done)
}
