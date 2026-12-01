package updates

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"
)

const (
	firstDelay = time.Minute
	interval   = 24 * time.Hour
	retryDelay = time.Hour       // after a failed fetch
	offPoll    = 5 * time.Minute // while the check is off: look at the setting again
	maxBody    = 64 << 10
	timeout    = 15 * time.Second
)

// Checker fetches versions.json about a minute after start and then daily;
// a failed fetch is tried again after an hour. While the check is turned
// off it fetches nothing and looks at the setting every few minutes, so
// turning it back on fetches soon.
type Checker struct {
	URL, Version string
	HTTP         *http.Client
	// Enabled is asked before every fetch and by Latest; nil means enabled.
	Enabled func(ctx context.Context) bool
	Log     *slog.Logger

	// Sleep waits for d and reports false when ctx ended. Nil uses a timer.
	Sleep func(ctx context.Context, d time.Duration) bool
	// Jitter returns the offset (about ±1h) added to the daily interval.
	Jitter func() time.Duration

	mu      sync.Mutex
	latest  Versions
	have    bool
	failing bool
}

func (c *Checker) enabled(ctx context.Context) bool {
	return c.Enabled == nil || c.Enabled(ctx)
}

func (c *Checker) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

// Latest returns the last good result; false before the first success or
// while checking is disabled.
func (c *Checker) Latest() (Versions, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !c.enabled(ctx) {
		return Versions{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest, c.have
}

func (c *Checker) Run(ctx context.Context) {
	sleep := c.Sleep
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) bool {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
				return true
			case <-ctx.Done():
				return false
			}
		}
	}
	jitter := c.Jitter
	if jitter == nil {
		jitter = func() time.Duration { return time.Duration(rand.Int64N(int64(2*time.Hour))) - time.Hour }
	}
	d := firstDelay
	for sleep(ctx, d) {
		switch c.check(ctx) {
		case checkOff:
			d = offPoll
		case checkFailed:
			d = retryDelay
		default:
			d = interval + jitter()
		}
	}
}

type checkResult int

const (
	checkOK checkResult = iota
	checkFailed
	checkOff
)

func (c *Checker) check(ctx context.Context) checkResult {
	if !c.enabled(ctx) {
		return checkOff
	}
	v, err := c.fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if !c.failing {
			c.log().Info("update check failed", "err", err)
		}
		c.failing = true
		return checkFailed
	}
	c.failing = false
	c.latest, c.have = v, true
	return checkOK
}

func (c *Checker) fetch(ctx context.Context) (Versions, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return Versions{}, err
	}
	req.Header.Set("User-Agent", "yomi-server/"+c.Version)
	client := c.HTTP
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Versions{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Versions{}, fmt.Errorf("status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return Versions{}, err
	}
	if len(body) > maxBody {
		return Versions{}, fmt.Errorf("response larger than %d bytes", maxBody)
	}
	return Parse(body)
}
