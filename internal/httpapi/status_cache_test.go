package httpapi

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestRefreshedFirstFetchSingleFlight: polls that arrive while the first
// (cold-cache) fetch runs wait for it instead of fetching too.
func TestRefreshedFirstFetchSingleFlight(t *testing.T) {
	e := newEnv(t)
	var r refreshed[int]
	var calls atomic.Int32
	release := make(chan struct{})
	fetch := func(context.Context) (int, error) {
		calls.Add(1)
		<-release
		return 42, nil
	}
	var wg sync.WaitGroup
	got := make([]int, 5)
	for i := range got {
		wg.Go(func() {
			v, _, err := get(e.api, &r, context.Background(), time.Minute, true, fetch)
			if err != nil {
				t.Error(err)
			}
			got[i] = v
		})
	}
	time.Sleep(100 * time.Millisecond) // let them all arrive
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("fetches = %d; want 1", n)
	}
	for i, v := range got {
		if v != 42 {
			t.Fatalf("caller %d got %d; want 42", i, v)
		}
	}
}
