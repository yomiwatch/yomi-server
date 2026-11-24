package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// refetchJob is a resumable background re-fetch of TMDB data for every
// matched title after a setting changed (the age ratings after the rating
// country, the texts after the metadata language). It keeps a marker in
// the settings, {<field>: value, "after": id} (resume after item id
// after), from the start until the re-fetch is done, updated after every
// batch, so an interrupted one (restart, no key, TMDB unreachable)
// resumes; see resume. Only the newest re-fetch (gen) writes the marker.
type refetchJob struct {
	a       *API
	key     string // settings key of the marker
	field   string // marker field with the value the re-fetch is for
	what    string // for log messages, e.g. "age ratings"
	current func(ctx context.Context) string
	run     func(ctx context.Context, after int64, save func(after int64) error) (int, error)
	// finished, when set, runs after every run that was not replaced.
	finished func(ctx context.Context)

	// cancel stops the running re-fetch (nil: none); gen counts re-fetches.
	mu     sync.Mutex
	cancel context.CancelFunc
	gen    int
}

// resumeTestHook, when set, runs in refetchJob.resume after the marker
// has been read (tests).
var resumeTestHook func()

// encodeMarker gives the marker for value and after, e.g.
// {"country":"DE","after":50}.
func (j *refetchJob) encodeMarker(value string, after int64) string {
	k, _ := json.Marshal(j.field)
	v, _ := json.Marshal(value)
	return fmt.Sprintf(`{%s:%s,"after":%d}`, k, v, after)
}

func (j *refetchJob) decodeMarker(raw string) (value string, after int64, ok bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return "", 0, false
	}
	if json.Unmarshal(m[j.field], &value) != nil {
		return "", 0, false
	}
	if a, found := m["after"]; found {
		n, err := strconv.ParseInt(string(a), 10, 64)
		if err != nil {
			return "", 0, false
		}
		after = n
	}
	return value, after, true
}

// resume continues an unfinished re-fetch (see the marker) in the
// background, unless one is running. A marker for another value than the
// current one starts over. The decision is made under mu, so it cannot
// replace a re-fetch that a change starts meanwhile.
func (j *refetchJob) resume() {
	if j.a.cfg.Matcher == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		return
	}
	ctx := context.Background()
	raw := j.a.setting(ctx, j.key)
	if raw == "" {
		return
	}
	cur := j.current(ctx)
	value, after, ok := j.decodeMarker(raw)
	if !ok || value != cur {
		value, after = cur, 0
	}
	if resumeTestHook != nil {
		resumeTestHook()
	}
	j.startLocked(value, after)
}

// restart starts the re-fetch over for the value as stored now (after it
// changed), replacing a running one.
func (j *refetchJob) restart() {
	if j.a.cfg.Matcher == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.startLocked(j.current(context.Background()), 0)
}

// startLocked starts the re-fetch for value after item id after in the
// background; a re-fetch that is still running is stopped first and its
// marker replaced. mu is held.
func (j *refetchJob) startLocked(value string, after int64) {
	a := j.a
	ctx, cancel := context.WithCancel(a.bgContext())
	if j.cancel != nil {
		j.cancel()
	}
	j.cancel = cancel
	j.gen++
	gen := j.gen
	if err := j.writeMarker(j.encodeMarker(value, after)); err != nil {
		a.log.Warn("storing the re-fetch marker failed", "what", j.what, "err", err)
	}
	// save stores the marker ("": remove it), unless a newer re-fetch has
	// taken over.
	save := func(marker string) error {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.gen != gen {
			return nil
		}
		return j.writeMarker(marker)
	}
	a.background(func(context.Context) {
		defer func() {
			j.mu.Lock()
			if j.gen == gen {
				j.cancel = nil
			}
			j.mu.Unlock()
			cancel()
		}()
		n, err := j.run(ctx, after, func(after int64) error {
			return save(j.encodeMarker(value, after))
		})
		switch {
		case ctx.Err() != nil: // replaced by a newer re-fetch, or the server stops
			return
		case errors.Is(err, tmdb.ErrNoKey):
			a.log.Info("no TMDB key: fetched again once there is one", "what", j.what)
		case err != nil:
			a.log.Warn("fetching again failed; it continues later", "what", j.what, "err", err)
		default:
			if err := save(""); err != nil {
				a.log.Warn("removing the re-fetch marker failed", "what", j.what, "err", err)
			}
			a.log.Info("fetched again", "what", j.what, j.field, value, "items", n)
		}
		if j.finished != nil {
			j.finished(ctx)
		}
	})
}

// writeMarker stores the marker, or removes it when marker is "".
func (j *refetchJob) writeMarker(marker string) error {
	ctx := context.WithoutCancel(j.a.bgContext())
	if marker == "" {
		_, err := j.a.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, j.key)
		return err
	}
	return j.a.setSetting(ctx, j.key, marker)
}
