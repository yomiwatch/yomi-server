package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

const (
	subtitleTimeout    = 15 * time.Minute // large 4K remuxes have to be read completely
	maxSubtitleSize    = 16 << 20
	maxSubtitleWorkers = 2
	// subtitleHoldCheck: how often a running conversion checks that it is
	// still wanted (subtitleCache.wanted).
	subtitleHoldCheck = 30 * time.Second
)

// isTextTrack: only these tracks get a WebVTT URL; the same rule as play.Decide.
func isTextTrack(s probe.Subtitle) bool { return !s.Image && play.IsTextSubtitle(s.Codec) }

// subtitleCache converts text subtitles to WebVTT once per (file, track)
// and keeps the result on disk. Concurrent requests for the same key share
// one extraction; at most maxSubtitleWorkers run at the same time. An
// extraction does not depend on the one request that started it: a TV
// that gives up leaves the work for the next one. But it stops (within
// holdCheck) once no one wants it any more: no request waits for it and
// no play session that asked for it is alive.
type subtitleCache struct {
	dir       string
	run       SubtitleFunc
	sem       chan struct{}
	holdCheck time.Duration

	mu       sync.Mutex
	inflight map[string]*subtitleJob
}

type subtitleJob struct {
	done chan struct{}
	err  error // set before close(done)

	// Under subtitleCache.mu: the requests waiting for it (wait) and the
	// play sessions that asked for the track.
	waiters  int
	sessions []string
}

func newSubtitleCache(dir string, run SubtitleFunc) *subtitleCache {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "yomi-subs")
	}
	return &subtitleCache{dir: dir, run: run, sem: make(chan struct{}, maxSubtitleWorkers), holdCheck: subtitleHoldCheck,
		inflight: map[string]*subtitleJob{}}
}

// wait waits for j to finish or ctx to end, counting as one of its
// waiters meanwhile; false when ctx ended first.
func (c *subtitleCache) wait(ctx context.Context, j *subtitleJob) bool {
	c.mu.Lock()
	j.waiters++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		j.waiters--
		c.mu.Unlock()
	}()
	select {
	case <-j.done:
		return true
	case <-ctx.Done():
		return false
	}
}

// wanted reports whether j still has a waiter or a live play session
// (alive). When not, it is taken out of inflight under the same lock, so a
// request that comes now starts a new conversion instead of getting this
// one's cancellation.
func (c *subtitleCache) wanted(key string, j *subtitleJob, alive func(string) bool) bool {
	c.mu.Lock()
	sessions := slices.Clone(j.sessions)
	waiting := j.waiters > 0
	c.mu.Unlock()
	if waiting || slices.ContainsFunc(sessions, alive) {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if j.waiters > 0 || len(j.sessions) != len(sessions) {
		return true // someone came meanwhile
	}
	if c.inflight[key] == j {
		delete(c.inflight, key)
	}
	return false
}

func (c *subtitleCache) path(fileID int64, index int) string {
	return filepath.Join(c.dir, fmt.Sprintf("%d-%d.vtt", fileID, index))
}

func exists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// startSubtitle starts the extraction (if needed) and returns the running
// or already finished job.
//
// index is the track number clients use (the cache key); src and stream are
// what to convert: a stream of the video file, or stream 0 of an external
// subtitle file. session ("" for none) is the play session that wants the
// track: the conversion goes on while it is alive, also with no request
// waiting (POST /play starts it ahead).
func (a *API) startSubtitle(fileID int64, index int, src string, stream int, session string) *subtitleJob {
	c := a.subs
	key := c.path(fileID, index)
	c.mu.Lock()
	defer c.mu.Unlock()
	if j, ok := c.inflight[key]; ok {
		if session != "" && !slices.Contains(j.sessions, session) {
			j.sessions = append(j.sessions, session)
		}
		return j
	}
	j := &subtitleJob{done: make(chan struct{})}
	if session != "" {
		j.sessions = []string{session}
	}
	// The source's size and mtime are part of the key: a subtitle file Yomi
	// replaced, or a video replaced at the same path (same file id), is
	// converted again.
	sig := sourceSig(src)
	if b, _ := os.ReadFile(key + ".src"); string(b) != sig {
		os.Remove(key)
	}
	if exists(key) {
		close(j.done)
		return j
	}
	c.inflight[key] = j
	a.background(func(base context.Context) {
		held, unwanted := context.WithCancel(base)
		defer unwanted()
		defer func() {
			c.mu.Lock()
			if c.inflight[key] == j {
				delete(c.inflight, key)
			}
			c.mu.Unlock()
			close(j.done)
		}()
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			t := time.NewTicker(c.holdCheck)
			defer t.Stop()
			for {
				select {
				case <-held.Done():
					return
				case <-t.C:
					if !c.wanted(key, j, a.cfg.Player.Alive) {
						unwanted()
						return
					}
				}
			}
		}()
		defer func() { unwanted(); <-stopped }()
		select {
		case c.sem <- struct{}{}:
			defer func() { <-c.sem }()
		case <-held.Done():
			j.err = held.Err()
			return
		}
		ctx, cancel := context.WithTimeout(held, subtitleTimeout)
		defer cancel()
		j.err = c.extract(ctx, src, stream, key)
		switch {
		case j.err == nil:
			os.WriteFile(key+".src", []byte(sig), 0o644)
		case held.Err() != nil && base.Err() == nil:
			a.log.Info("subtitle conversion stopped: no one waits for it any more", "file", fileID, "track", index)
		default:
			a.log.Warn("converting subtitle failed", "file", fileID, "track", index, "err", j.err)
		}
	})
	return j
}

// extract writes to a temporary file and only renames it on success, so
// the cache never holds a partial file.
func (c *subtitleCache) extract(ctx context.Context, src string, index int, dst string) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, ".tmp-*.vtt")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after rename
	err = c.run(ctx, src, index, &limitWriter{w: tmp, n: maxSubtitleSize})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if len(p) > l.n {
		return 0, errors.New("subtitle too large")
	}
	l.n -= len(p)
	return l.w.Write(p)
}

// subtitles: GET /api/v1/stream/{token}/{session}/subtitles/{index}.vtt
// serves a text subtitle track of the session's file as WebVTT, from the
// cache or after conversion (which already starts at POST /play with a
// chosen text track). {token} is the session's stream key. The request
// waits for the conversion as long as the client waits.
//
// Times: the cues are in media time (from the start of the file), while
// the stream starts at startSeconds (stream time 0 = startSeconds). The app
// subtracts startSeconds from the cue times (or shifts the track).
func (a *API) subtitles(w http.ResponseWriter, r *http.Request) {
	rec := a.streamRecord(w, r)
	if rec == nil {
		return
	}
	fileID := rec.fileID
	idxStr, isVTT := strings.CutSuffix(r.PathValue("name"), ".vtt")
	index, err := strconv.Atoi(idxStr)
	if err != nil || !isVTT {
		writeError(w, http.StatusNotFound, apierr.CodeSubtitleNotFound, "subtitle not found")
		return
	}
	f, err := a.catalog.FileByID(r.Context(), fileID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && f.Problem != "") {
		writeError(w, http.StatusNotFound, apierr.CodeSubtitleNotFound, "subtitle not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	// A file of a title above the profile's age limit does not exist for it
	// (the limit may have been lowered since the session started).
	if allowed, err := a.catalog.Allowed(r.Context(), rec.profileID, f.ItemID); err != nil {
		a.internal(w, err)
		return
	} else if !allowed {
		writeError(w, http.StatusNotFound, apierr.CodeSubtitleNotFound, "subtitle not found")
		return
	}
	external, err := a.externalTracks(r.Context(), f)
	if err != nil {
		a.internal(w, err)
		return
	}
	src, stream, ok := subtitleSource(f, external, index)
	if !ok {
		writeError(w, http.StatusNotFound, apierr.CodeSubtitleNotFound, "subtitle not found")
		return
	}
	if index < catalog.ExternalBase {
		i := slices.IndexFunc(f.Info.Subtitles, func(s probe.Subtitle) bool { return s.Index == index })
		if !isTextTrack(f.Info.Subtitles[i]) {
			writeError(w, http.StatusNotFound, apierr.CodeSubtitleIsImage, "this is an image subtitle; it can only be burned in")
			return
		}
	}
	j := a.startSubtitle(fileID, index, src, stream, rec.sessionID)
	if !a.subs.wait(r.Context(), j) {
		return
	}
	if j.err != nil {
		writeError(w, http.StatusBadGateway, apierr.CodeSubtitleConversionFailed, "subtitle could not be converted")
		return
	}
	vtt, err := os.Open(a.subs.path(fileID, index))
	if err != nil {
		writeError(w, http.StatusBadGateway, apierr.CodeSubtitleConversionFailed, "subtitle could not be converted")
		return
	}
	defer vtt.Close()
	fi, err := vtt.Stat()
	if err != nil {
		a.internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	http.ServeContent(w, r, "", fi.ModTime(), vtt)
}

// externalTracks are the external subtitle tracks on offer for a file.
func (a *API) externalTracks(ctx context.Context, f catalog.File) ([]catalog.ExternalTrack, error) {
	_, embedded := catalog.Tracks(f.Info)
	return a.catalog.ExternalTracks(ctx, f.ID, embedded)
}

// subtitleSource says what to convert for track index of file f: the video
// file's stream, or stream 0 of the external subtitle file on offer. ok is
// false when there is no such track.
func subtitleSource(f catalog.File, external []catalog.ExternalTrack, index int) (src string, stream int, ok bool) {
	if index < catalog.ExternalBase {
		return f.Path, index, slices.ContainsFunc(f.Info.Subtitles, func(s probe.Subtitle) bool { return s.Index == index })
	}
	for _, x := range external {
		if x.Track.Index == index {
			return x.Sub.Path, 0, true
		}
	}
	return "", 0, false
}

// sourceSig identifies a version of a source file by size and mtime.
func sourceSig(src string) string {
	fi, err := os.Stat(src)
	if err != nil {
		return "missing"
	}
	return fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano())
}

// SubtitleVTT converts embedded text track index of a file to WebVTT
// through the cache playback uses (the same files and worker limit) and
// returns it: the subtitle worker's reference.
func (a *API) SubtitleVTT(ctx context.Context, fileID int64, path string, index int) ([]byte, error) {
	if index < 0 || index >= catalog.ExternalBase {
		return nil, errors.New("not an embedded track")
	}
	j := a.startSubtitle(fileID, index, path, index, "")
	if !a.subs.wait(ctx, j) {
		return nil, ctx.Err()
	}
	if j.err != nil {
		return nil, j.err
	}
	return os.ReadFile(a.subs.path(fileID, index))
}
