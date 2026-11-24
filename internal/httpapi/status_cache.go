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
// than its TTL, gets it again in the background; at most one refresh runs
// at a time. checkedAt is when the value was last got.
type refreshed[T any] struct {
	mu        sync.Mutex
	val       T
	checkedAt time.Time
	known     bool
	running   bool
}

// get returns the cached value and whether there is one. A missing or
// stale value is fetched with fetch in the background (detached from the
// request); with waitFirst the very first value is fetched right away
// instead, so the first answer is not empty. A failed fetch keeps the old
// value and is retried after ttl.
func get[T any](a *API, r *refreshed[T], ctx context.Context, ttl time.Duration, waitFirst bool,
	fetch func(ctx context.Context) (T, error)) (T, bool, error) {
	now := a.now()
	r.mu.Lock()
	if !r.known && waitFirst {
		r.mu.Unlock()
		v, err := fetch(ctx)
		if err != nil {
			var zero T
			return zero, false, err
		}
		r.mu.Lock()
		if !r.known { // a background fetch may have been quicker
			r.val, r.checkedAt, r.known = v, now, true
		}
		v = r.val
		r.mu.Unlock()
		return v, true, nil
	}
	v, known := r.val, r.known
	if (!known || now.Sub(r.checkedAt) >= ttl) && !r.running {
		r.running = true
		a.background(func(ctx context.Context) {
			nv, err := fetch(ctx)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.running = false
			r.checkedAt = a.now()
			if err != nil {
				a.log.Warn("refreshing a status value failed", "err", err)
				return
			}
			r.val, r.known = nv, true
		})
	}
	r.mu.Unlock()
	return v, known, nil
}
