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
// the settings, {<field>: value, "after": id, "failed": [ids]} (resume
// after item id after; failed, left out when empty, are the items whose
// lookup failed, retried first), from the start until the re-fetch is
// done, updated as it goes, so an interrupted one (restart, no key, TMDB
// unreachable) resumes and failed items are retried without going through
// everything after them again; see resume. Only the newest re-fetch (gen)
// writes the marker.
type refetchJob struct {
	a       *API
	key     string // settings key of the marker
	field   string // marker field with the value the re-fetch is for
	what    string // for log messages, e.g. "age ratings"
	current func(ctx context.Context) string
	run     func(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error) (int, error)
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

// encodeMarker gives the marker for value, after and failed, e.g.
// {"country":"DE","after":50} or {"language":"de-DE","after":50,"failed":[7]}.
func (j *refetchJob) encodeMarker(value string, after int64, failed []int64) string {
	k, _ := json.Marshal(j.field)
	v, _ := json.Marshal(value)
	out := fmt.Sprintf(`{%s:%s,"after":%d`, k, v, after)
	if len(failed) > 0 {
		f, _ := json.Marshal(failed)
		out += `,"failed":` + string(f)
	}
	return out + "}"
}

func (j *refetchJob) decodeMarker(raw string) (value string, after int64, failed []int64, ok bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return "", 0, nil, false
	}
	if json.Unmarshal(m[j.field], &value) != nil {
		return "", 0, nil, false
	}
	if a, found := m["after"]; found {
		n, err := strconv.ParseInt(string(a), 10, 64)
		if err != nil {
			return "", 0, nil, false
		}
		after = n
	}
	if f, found := m["failed"]; found && json.Unmarshal(f, &failed) != nil {
		return "", 0, nil, false
	}
	return value, after, failed, true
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
	value, after, failed, ok := j.decodeMarker(raw)
	if !ok || value != cur {
		value, after, failed = cur, 0, nil
	}
	if resumeTestHook != nil {
		resumeTestHook()
	}
	j.startLocked(value, after, failed)
}

// restart starts the re-fetch over for the value as stored now (after it
// changed), replacing a running one.
func (j *refetchJob) restart() {
	if j.a.cfg.Matcher == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.startLocked(j.current(context.Background()), 0, nil)
}

// startLocked starts the re-fetch for value (first the items of retry,
// then those after item id after) in the background; a re-fetch that is still running is stopped first and its
// marker replaced. mu is held.
func (j *refetchJob) startLocked(value string, after int64, retry []int64) {
	a := j.a
	ctx, cancel := context.WithCancel(a.bgContext())
	if j.cancel != nil {
		j.cancel()
	}
	j.cancel = cancel
	j.gen++
	gen := j.gen
	if err := j.writeMarker(j.encodeMarker(value, after, retry)); err != nil {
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
		n, err := j.run(ctx, after, retry, func(after int64, failed []int64) error {
			return save(j.encodeMarker(value, after, failed))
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
