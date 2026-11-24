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
// than its TTL, gets it again in the background; at most one fetch runs at
// a time. checkedAt is when the value was last got.
type refreshed[T any] struct {
	mu        sync.Mutex
	val       T
	checkedAt time.Time
	known     bool
	running   bool
	done      chan struct{} // closed when the running fetch ends
	lastErr   error         // of the last fetch
}

// get returns the cached value and whether there is one. A missing or
// stale value is fetched with fetch in the background (detached from the
// request); with waitFirst the very first value is fetched right away
// instead, so the first answer is not empty, and polls arriving meanwhile
// wait for that one fetch (single flight). A failed fetch keeps the old
// value and is retried after ttl (the first one by the next poll).
func get[T any](a *API, r *refreshed[T], ctx context.Context, ttl time.Duration, waitFirst bool,
	fetch func(ctx context.Context) (T, error)) (T, bool, error) {
	r.mu.Lock()
	if !r.known && waitFirst {
		if r.running { // follow the fetch that runs
			done := r.done
			r.mu.Unlock()
			select {
			case <-done:
			case <-ctx.Done():
				var zero T
				return zero, false, ctx.Err()
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.val, r.known, r.lastErr
		}
		r.start()
		r.mu.Unlock()
		// Not cancelled with this request: others may wait for it.
		v, err := fetch(context.WithoutCancel(ctx))
		r.mu.Lock()
		defer r.mu.Unlock()
		r.finish(a.now(), v, err)
		return r.val, r.known, err
	}
	v, known := r.val, r.known
	if (!known || a.now().Sub(r.checkedAt) >= ttl) && !r.running {
		r.start()
		a.background(func(ctx context.Context) {
			nv, err := fetch(ctx)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.finish(a.now(), nv, err)
			if err != nil {
				a.log.Warn("refreshing a status value failed", "err", err)
			}
		})
	}
	r.mu.Unlock()
	return v, known, nil
}

// start marks a fetch as running; r.mu is locked.
func (r *refreshed[T]) start() {
	r.running, r.done = true, make(chan struct{})
}

// finish stores the outcome of the running fetch; r.mu is locked.
func (r *refreshed[T]) finish(now time.Time, v T, err error) {
	r.running, r.checkedAt, r.lastErr = false, now, err
	if err == nil {
		r.val, r.known = v, true
	}
	close(r.done)
}
