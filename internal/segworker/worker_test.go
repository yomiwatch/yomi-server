package segworker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/segments"
	"github.com/yomiwatch/yomi-server/internal/segsettings"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
	"github.com/yomiwatch/yomi-server/internal/theintrodb"
)

// probeChapters: 2800 s, an intro and the credits as chapters.
const probeChapters = `{"format":{"format_name":"matroska,webm","duration":"2800.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"}],
"chapters":[{"start_time":"0.000","end_time":"60.000","tags":{"title":"Intro"}},
{"start_time":"60.000","end_time":"2600.000","tags":{"title":"Chapter 2"}},
{"start_time":"2600.000","end_time":"2800.000","tags":{"title":"Credits"}}]}`

// probeOld: 2800 s, probed before chapters were stored (no chapters key).
const probeOld = `{"format":{"format_name":"matroska,webm","duration":"2800.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"}]}`

// probeNoChapters: 2800 s, probed with chapters, none there.
const probeNoChapters = `{"format":{"format_name":"matroska,webm","duration":"2800.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"}],"chapters":[]}`

// introReply is a TheIntroDB answer for a 2800 s release: an intro and
// the credits, certain.
const introReply = `{"group_duration_ms":2800000,
"intro":[{"start_ms":30000,"end_ms":90000,"confidence":0.9,"submission_count":5}],
"recap":[],"credits":[{"start_ms":2650000,"end_ms":null,"confidence":0.9,"submission_count":5}],"preview":[]}`

type reply struct {
	status int
	body   string
	header map[string]string
}

type env struct {
	t      *testing.T
	ctx    context.Context
	db     *sql.DB
	w      *Worker
	now    time.Time
	lib    int64
	events *events.Log
	entry  providers.Entry

	mu      sync.Mutex
	reqs    []url.Values
	respond func(q url.Values) reply
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, ctx: context.Background(), db: d, now: time.Now().Truncate(time.Second)}
	e.respond = func(url.Values) reply { return reply{status: 404, body: `{"error":"x","code":"no_submissions"}`} }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if k := r.Header.Get("Authorization"); k != "" {
			q.Set("auth", k)
		}
		e.mu.Lock()
		e.reqs = append(e.reqs, q)
		rep := e.respond(q)
		e.mu.Unlock()
		for k, v := range rep.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rep.status)
		io.WriteString(w, rep.body)
	}))
	t.Cleanup(srv.Close)
	e.events = events.New(d, func() time.Time { return e.now })
	r, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media')`)
	if err != nil {
		t.Fatal(err)
	}
	e.lib, _ = r.LastInsertId()
	client := theintrodb.New("Yomi test", theintrodb.WithBaseURL(srv.URL), theintrodb.WithPacing(0))
	e.entry = Entry(client)
	e.w = New(Config{DB: d, FFprobe: "/does/not/exist/ffprobe", Client: client,
		Providers: []providers.Entry{e.entry}, Events: e.events,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return e.now }})
	return e
}

func (e *env) exec(q string, args ...any) sql.Result {
	e.t.Helper()
	r, err := e.db.Exec(q, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) set(k, v string) {
	e.t.Helper()
	e.exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v)
}

func (e *env) file(itemID int64, name, probe string) int64 {
	e.t.Helper()
	r := e.exec(`INSERT INTO files(item_id, path, size, probe_json, video_width) VALUES(?, ?, 5, ?, 1920)`, itemID, "/media/"+name, probe)
	id, _ := r.LastInsertId()
	return id
}

// movie adds a movie with one file; added is Unix seconds.
func (e *env) movie(name string, tmdb int64, probe string, added int64) (itemID, fileID int64) {
	e.t.Helper()
	var t any
	if tmdb != 0 {
		t = tmdb
	}
	r := e.exec(`INSERT INTO items(kind, library_id, title, tmdb_id, added_at) VALUES('movie', ?, ?, ?, ?)`, e.lib, name, t, added)
	itemID, _ = r.LastInsertId()
	return itemID, e.file(itemID, name+".mkv", probe)
}

// series adds a series with one season.
func (e *env) series(name string, tmdb int64, season int) (seriesID, seasonID int64) {
	e.t.Helper()
	r := e.exec(`INSERT INTO items(kind, library_id, title, tmdb_id, added_at) VALUES('series', ?, ?, ?, 1)`, e.lib, name, tmdb)
	seriesID, _ = r.LastInsertId()
	r = e.exec(`INSERT INTO items(kind, parent_id, library_id, title, season, added_at) VALUES('season', ?, ?, 'S', ?, 1)`, seriesID, e.lib, season)
	seasonID, _ = r.LastInsertId()
	return
}

func (e *env) episode(seasonID int64, season, episode int, probe string, added int64) (itemID, fileID int64) {
	e.t.Helper()
	r := e.exec(`INSERT INTO items(kind, parent_id, library_id, title, season, episode, added_at) VALUES('episode', ?, ?, 'E', ?, ?, ?)`,
		seasonID, e.lib, season, episode, added)
	itemID, _ = r.LastInsertId()
	return itemID, e.file(itemID, fmt.Sprintf("s%02de%02d-%d.mkv", season, episode, itemID), probe)
}

func (e *env) requests() []url.Values {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]url.Values(nil), e.reqs...)
}

func (e *env) clearRequests() {
	e.mu.Lock()
	e.reqs = nil
	e.mu.Unlock()
}

func (e *env) wake() {
	e.t.Helper()
	e.w.wakeUp(e.ctx)
}

func (e *env) lookup(fileID int64, source string) (result string, checked int64) {
	e.t.Helper()
	err := e.db.QueryRow(`SELECT result, checked_at FROM segment_lookups WHERE file_id = ? AND source = ?`, fileID, source).Scan(&result, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return
}

type segRow struct {
	kind    string
	start   float64
	end     *float64
	certain bool
}

func (e *env) segs(fileID int64, source string) []segRow {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT kind, start_s, end_s, certain FROM segments WHERE file_id = ? AND source = ? ORDER BY start_s`, fileID, source)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []segRow
	for rows.Next() {
		var s segRow
		var end sql.NullFloat64
		if err := rows.Scan(&s.kind, &s.start, &end, &s.certain); err != nil {
			e.t.Fatal(err)
		}
		if end.Valid {
			v := end.Float64
			s.end = &v
		}
		out = append(out, s)
	}
	return out
}

func (e *env) lastEvent() *events.Event {
	e.t.Helper()
	l, err := e.events.List(e.ctx, 10)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, ev := range l {
		if ev.Kind == events.KindSegmentsRun {
			return &ev
		}
	}
	return nil
}

// onlyChapters switches TheIntroDB off.
func (e *env) onlyChapters() {
	e.set(segments.KeySources, `[{"id":"chapters","enabled":true},{"id":"theintrodb","enabled":false}]`)
}

// onlyTheIntroDB switches chapters off.
func (e *env) onlyTheIntroDB() {
	e.set(segments.KeySources, `[{"id":"chapters","enabled":false},{"id":"theintrodb","enabled":true}]`)
}

func TestWorkerChaptersFromProbeJSON(t *testing.T) {
	e := newEnv(t)
	e.onlyChapters()
	_, f := e.movie("Film", 1, probeChapters, 1)
	_, g := e.movie("Plain", 2, probeNoChapters, 1)
	e.wake()
	got := e.segs(f, segments.SourceChapters)
	if len(got) != 2 || got[0].kind != "intro" || got[0].start != 0 || got[0].end == nil || *got[0].end != 60 || !got[0].certain ||
		got[1].kind != "credits" || got[1].start != 2600 || got[1].end != nil {
		t.Fatalf("segments = %+v", got)
	}
	if r, at := e.lookup(f, segments.SourceChapters); r != "found" || at != e.now.Unix() {
		t.Fatalf("lookup = %q %d", r, at)
	}
	if r, _ := e.lookup(g, segments.SourceChapters); r != "not_found" {
		t.Fatalf("lookup without chapters = %q", r)
	}
	if len(e.requests()) != 0 {
		t.Fatal("TheIntroDB asked while off")
	}
	ev := e.lastEvent()
	if ev == nil || ev.Data["found"] != float64(1) || ev.Data["notFound"] != float64(1) || ev.Data["stopped"] != nil {
		t.Fatalf("event = %+v", ev)
	}
}

// fakeFFprobe writes a script that answers chapters and counts its calls.
func fakeFFprobe(t *testing.T) (path string, calls func() int) {
	t.Helper()
	dir := t.TempDir()
	count := filepath.Join(dir, "calls")
	path = filepath.Join(dir, "ffprobe.sh")
	body := "#!/bin/sh\necho x >> " + count + "\n" +
		`echo '{"chapters":[{"start_time":"0","end_time":"45","tags":{"title":"Opening"}},{"start_time":"45","end_time":"2800","tags":{"title":"Main"}}]}'` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, func() int {
		b, _ := os.ReadFile(count)
		return strings.Count(string(b), "x")
	}
}

func TestWorkerRunsChaptersProbeForOldFiles(t *testing.T) {
	e := newEnv(t)
	e.onlyChapters()
	script, calls := fakeFFprobe(t)
	e.w.cfg.FFprobe = script
	_, f := e.movie("Old", 1, probeOld, 1)
	e.wake()
	if calls() != 1 {
		t.Fatalf("ffprobe calls = %d", calls())
	}
	got := e.segs(f, segments.SourceChapters)
	if len(got) != 1 || got[0].kind != "intro" || *got[0].end != 45 {
		t.Fatalf("segments = %+v", got)
	}
	e.now = e.now.Add(time.Hour)
	e.wake()
	if calls() != 1 {
		t.Fatalf("ffprobe ran again: %d", calls())
	}
}

func TestWorkerChaptersProbeError(t *testing.T) {
	e := newEnv(t)
	e.onlyChapters()
	_, f := e.movie("Old", 1, probeOld, 1)
	e.wake() // ffprobe does not exist
	if r, _ := e.lookup(f, segments.SourceChapters); r != "error" {
		t.Fatalf("lookup = %q", r)
	}
}

func TestWorkerLooksUpEpisode(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	_, season := e.series("Show", 1396, 1)
	_, f := e.episode(season, 1, 2, probeNoChapters, 1)
	e.wake()
	reqs := e.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %v", reqs)
	}
	q := reqs[0]
	if q.Get("tmdb_id") != "1396" || q.Get("season") != "1" || q.Get("episode") != "2" || q.Get("duration_ms") != "2800000" || q.Get("auth") != "" {
		t.Fatalf("query = %v", q)
	}
	got := e.segs(f, segments.SourceTheIntroDB)
	if len(got) != 2 || got[0].kind != "intro" || got[0].start != 30 || !got[0].certain || got[1].kind != "credits" || got[1].end != nil {
		t.Fatalf("segments = %+v", got)
	}
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "found" {
		t.Fatalf("lookup = %q", r)
	}
	if ev := e.lastEvent(); ev == nil || ev.Data["found"] != float64(1) {
		t.Fatalf("event = %+v", ev)
	}
	// With a key: sent as a bearer token.
	e.set("subprovider.theintrodb.apiKey", "k1")
	_, g := e.movie("Film", 603, probeNoChapters, 1)
	e.clearRequests()
	e.wake()
	reqs = e.requests()
	if len(reqs) != 1 || reqs[0].Get("tmdb_id") != "603" || reqs[0].Has("season") || reqs[0].Get("auth") != "Bearer k1" {
		t.Fatalf("requests = %v", reqs)
	}
	if r, _ := e.lookup(g, segments.SourceTheIntroDB); r != "found" {
		t.Fatalf("movie lookup = %q", r)
	}
}

// A file without a TMDB match (or an episode without its number) is not
// looked up with TheIntroDB and nothing is recorded: once it is matched
// (which forgets the file's lookups) it is looked up.
func TestWorkerWaitsForTMDBMatch(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	movie, f := e.movie("Unmatched", 0, probeNoChapters, e.now.Unix()) // recent: first in line
	_, season := e.series("Show", 1396, 1)
	id, g := e.episode(season, 1, 1, probeNoChapters, 1)
	e.exec(`UPDATE items SET episode = NULL WHERE id = ?`, id)
	unmatched, season2 := e.series("Other", 0, 1)
	_, h := e.episode(season2, 1, 1, probeNoChapters, 1)
	e.exec(`UPDATE items SET tmdb_id = NULL WHERE id = ?`, unmatched)
	e.wake()
	if len(e.requests()) != 0 {
		t.Fatalf("requests = %v", e.requests())
	}
	for _, id := range []int64{f, g, h} {
		if r, _ := e.lookup(id, segments.SourceTheIntroDB); r != "" {
			t.Fatalf("lookup %d = %q", id, r)
		}
	}
	e.exec(`UPDATE items SET tmdb_id = 603 WHERE id = ?`, movie)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "found" || len(e.segs(f, segments.SourceTheIntroDB)) == 0 {
		t.Fatalf("matched movie: lookup = %q", r)
	}
}

func TestWorkerFoundWithoutUsableSegments(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	// The credits start in the first half: not sane, dropped.
	e.respond = func(url.Values) reply {
		return reply{status: 200, body: `{"group_duration_ms":2800000,"intro":[],"recap":[],
			"credits":[{"start_ms":100000,"end_ms":null}],"preview":[]}`}
	}
	_, f := e.movie("Film", 603, probeNoChapters, 1)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "not_found" {
		t.Fatalf("lookup = %q", r)
	}
	if got := e.segs(f, segments.SourceTheIntroDB); len(got) != 0 {
		t.Fatalf("segments = %+v", got)
	}
}

func TestWorkerLooksUpNewFile(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	item, f := e.movie("Film", 603, probeNoChapters, 1)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "found" {
		t.Fatalf("lookup = %q", r)
	}
	// A new release replaces the file.
	e.exec(`DELETE FROM files WHERE id = ?`, f)
	g := e.file(item, "Film.2160p.mkv", probeNoChapters)
	e.clearRequests()
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatalf("requests = %v", e.requests())
	}
	if r, _ := e.lookup(g, segments.SourceTheIntroDB); r != "found" {
		t.Fatalf("new file lookup = %q", r)
	}
	if len(e.segs(f, segments.SourceTheIntroDB)) != 0 {
		t.Fatal("old file's segments left")
	}
}

func TestWorkerRetryIntervals(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	_, f := e.movie("Film", 603, probeNoChapters, 1)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "not_found" || len(e.requests()) != 1 {
		t.Fatalf("lookup = %q, requests %d", r, len(e.requests()))
	}
	start := e.now
	e.now = start.Add(7*24*time.Hour - time.Minute)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatal("not_found retried before 7 days")
	}
	e.respond = func(url.Values) reply { return reply{status: 500, body: `{}`} }
	e.now = start.Add(7 * 24 * time.Hour)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "error" || len(e.requests()) != 2 {
		t.Fatalf("lookup = %q, requests %d", r, len(e.requests()))
	}
	start = e.now
	e.now = start.Add(59 * time.Minute)
	e.wake()
	if len(e.requests()) != 2 {
		t.Fatal("error retried before an hour")
	}
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	e.now = start.Add(time.Hour)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "found" || len(e.requests()) != 3 {
		t.Fatalf("lookup = %q, requests %d", r, len(e.requests()))
	}
	// An error on a refresh keeps the segments found before.
	e.respond = func(url.Values) reply { return reply{status: 500, body: `{}`} }
	e.now = e.now.Add(30 * 24 * time.Hour)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "error" || len(e.requests()) != 4 || len(e.segs(f, segments.SourceTheIntroDB)) != 2 {
		t.Fatalf("lookup = %q, requests %d, segments %+v", r, len(e.requests()), e.segs(f, segments.SourceTheIntroDB))
	}
}

func TestWorkerStopsAtDailyLimit(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.respond = func(url.Values) reply {
		return reply{status: 429, body: `{"error":"limit","code":"usage_limit_exceeded"}`, header: map[string]string{"X-UsageLimit-Reset": "3600"}}
	}
	_, f := e.movie("A", 1, probeNoChapters, 2)
	_, g := e.movie("B", 2, probeNoChapters, 1)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatalf("requests = %d", len(e.requests()))
	}
	st, err := e.w.Status(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Unix(st.StoppedUntil, 0)
	if d := time.Until(until); d < 59*time.Minute || d > time.Hour+time.Minute {
		t.Fatalf("stoppedUntil = %v", until)
	}
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "" {
		t.Fatalf("lookup stored at the limit: %q", r)
	}
	if ev := e.lastEvent(); ev == nil || ev.Data["stopped"] != "daily_limit" {
		t.Fatalf("event = %+v", ev)
	}
	// A restart remembers it.
	e.w = New(e.w.cfg)
	if st, _ := e.w.Status(e.ctx); st.StoppedUntil != until.Unix() {
		t.Fatalf("after restart stoppedUntil = %d, want %d", st.StoppedUntil, until.Unix())
	}
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	e.now = e.now.Add(30 * time.Minute)
	e.w.Queue(1)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatal("asked before the reset")
	}
	e.now = until.Add(time.Second)
	e.wake()
	if len(e.requests()) != 3 {
		t.Fatalf("requests after the reset = %d", len(e.requests()))
	}
	for _, id := range []int64{f, g} {
		if r, _ := e.lookup(id, segments.SourceTheIntroDB); r != "found" {
			t.Fatalf("lookup %d = %q", id, r)
		}
	}
	if st, _ := e.w.Status(e.ctx); st.StoppedUntil != 0 {
		t.Fatalf("still stopped: %d", st.StoppedUntil)
	}
}

func TestWorkerQueueFirst(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.w.batch = 1
	old, _ := e.movie("Old", 10, probeNoChapters, 1)
	e.movie("Newer", 20, probeNoChapters, 5)
	e.movie("Newest", 30, probeNoChapters, 9)
	e.w.Queue(old)
	if st, _ := e.w.Status(e.ctx); st.Queued != 1 {
		t.Fatalf("queued = %d", st.Queued)
	}
	e.wake()
	reqs := e.requests()
	if len(reqs) != 2 || reqs[0].Get("tmdb_id") != "10" || reqs[1].Get("tmdb_id") != "30" {
		t.Fatalf("requests = %v", reqs)
	}
	if st, _ := e.w.Status(e.ctx); st.Queued != 0 {
		t.Fatalf("queued after = %d", st.Queued)
	}
}

func TestWorkerOrder(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	day := int64(24 * 3600)
	now := e.now.Unix()
	e.movie("Old", 10, probeNoChapters, now-30*day)
	e.movie("Older", 11, probeNoChapters, now-40*day)
	e.movie("Recent", 12, probeNoChapters, now-2*day)
	_, season := e.series("Watched", 13, 1)
	ep, _ := e.episode(season, 1, 1, probeNoChapters, now-50*day)
	e.episode(season, 1, 2, probeNoChapters, now-60*day)
	r := e.exec(`INSERT INTO profiles(name) VALUES('Anna')`)
	pid, _ := r.LastInsertId()
	e.exec(`INSERT INTO progress(profile_id, item_id, position_s) VALUES(?, ?, 10)`, pid, ep)
	e.wake()
	var got []string
	for _, q := range e.requests() {
		got = append(got, q.Get("tmdb_id")+"/"+q.Get("episode"))
	}
	if want := "12/ 13/1 13/2 10/ 11/"; strings.Join(got, " ") != want {
		t.Fatalf("order = %v, want %s", got, want)
	}
}

func TestWorkerSkipsDisabledSource(t *testing.T) {
	e := newEnv(t)
	e.onlyChapters()
	_, f := e.movie("Film", 603, probeChapters, 1)
	e.wake()
	if len(e.requests()) != 0 {
		t.Fatal("TheIntroDB asked while switched off")
	}
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "" {
		t.Fatalf("lookup = %q", r)
	}
	// Removed from the providers: not asked either, even when its switch is on.
	e.set(segments.KeySources, `[{"id":"chapters","enabled":false},{"id":"theintrodb","enabled":true}]`)
	e.set(providers.KeyAdded, `["tmdb"]`)
	e.wake()
	if len(e.requests()) != 0 {
		t.Fatal("TheIntroDB asked while removed")
	}
	st, _ := e.w.Status(e.ctx)
	if st.Enabled {
		t.Fatalf("status = %+v", st)
	}
}

func TestWorkerStatus(t *testing.T) {
	e := newEnv(t)
	e.onlyChapters()
	e.movie("Film", 603, probeChapters, 1)
	e.movie("Plain", 604, probeNoChapters, 1)
	item, _ := e.movie("Broken", 605, probeNoChapters, 1)
	e.exec(`UPDATE files SET problem = 'no_video' WHERE item_id = ?`, item)
	e.wake()
	st, err := e.w.Status(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (segsettings.Status{Enabled: true, Files: 2, WithSegments: 1}); st != want {
		t.Fatalf("status = %+v, want %+v", st, want)
	}
	// Chapters switched off: their segments do not count.
	e.onlyTheIntroDB()
	if st, _ := e.w.Status(e.ctx); st.WithSegments != 0 || !st.Enabled {
		t.Fatalf("status = %+v", st)
	}
}

func TestWorkerUnauthorizedPauses(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.set("subprovider.theintrodb.apiKey", "bad")
	e.respond = func(url.Values) reply { return reply{status: 401, body: `{"error":"bad key"}`} }
	_, f := e.movie("A", 1, probeNoChapters, 2)
	e.movie("B", 2, probeNoChapters, 1)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatalf("requests = %d", len(e.requests()))
	}
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "" {
		t.Fatalf("lookup = %q", r)
	}
	if ev := e.lastEvent(); ev == nil || ev.Data["stopped"] != "unauthorized" {
		t.Fatalf("event = %+v", ev)
	}
	e.now = e.now.Add(time.Hour)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatal("asked again with the refused key")
	}
	// A new key is tried right away.
	e.set("subprovider.theintrodb.apiKey", "good")
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	e.wake()
	if len(e.requests()) != 3 {
		t.Fatalf("requests with the new key = %d", len(e.requests()))
	}
}

func TestEntryTest(t *testing.T) {
	e := newEnv(t)
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	if rem, err := e.entry.Test(e.ctx, subprovider.Config{"apiKey": "k"}); err != nil || rem != nil {
		t.Fatalf("test = %v, %v", rem, err)
	}
	if q := e.requests()[0]; q.Get("auth") != "Bearer k" {
		t.Fatalf("query = %v", q)
	}
	e.respond = func(url.Values) reply { return reply{status: 403, body: `{}`} }
	_, err := e.entry.Test(e.ctx, subprovider.Config{"apiKey": "k"})
	var up *subsettings.UpstreamError
	if !errors.As(err, &up) || !errors.Is(err, theintrodb.ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
	if e.entry.ID != "theintrodb" || e.entry.Kind != providers.KindSegments || !e.entry.Removable ||
		e.entry.DefaultAdded == nil || !e.entry.DefaultAdded(func(string) (string, bool) { return "", false }) {
		t.Fatalf("entry = %+v", e.entry)
	}
	b, _ := json.Marshal(e.entry.Fields)
	if len(e.entry.Fields) != 1 || e.entry.Fields[0].Name != "apiKey" || !e.entry.Fields[0].Secret || !e.entry.Fields[0].Optional ||
		e.entry.Fields[0].Max != 256 {
		t.Fatalf("fields = %s", b)
	}
}

func TestWorkerRunWakesOnQueue(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	item, f := e.movie("A", 1, probeNoChapters, 2)
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.w.Run(ctx); close(done) }()
	e.w.Queue(item)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r, _ := e.lookup(f, segments.SourceTheIntroDB); r == "found" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queue did not wake the worker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestWorkerWaitsOutRateWindow(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	e.respond = func(url.Values) reply {
		return reply{status: 429, body: `{"error":"slow down"}`, header: map[string]string{"X-RateLimit-Reset": "5"}}
	}
	item, f := e.movie("A", 1, probeNoChapters, 2)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatalf("requests = %d", len(e.requests()))
	}
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "" {
		t.Fatalf("lookup stored at the window limit: %q", r)
	}
	if st, _ := e.w.Status(e.ctx); st.StoppedUntil != 0 {
		t.Fatalf("a window limit shows as a daily stop: %d", st.StoppedUntil)
	}
	e.respond = func(url.Values) reply { return reply{status: 200, body: introReply} }
	// A TV opens the item inside the window: not asked yet.
	e.w.Queue(item)
	e.wake()
	if len(e.requests()) != 1 {
		t.Fatal("asked inside the rate window")
	}
	e.now = e.now.Add(10 * time.Second)
	e.w.Queue(item)
	e.wake()
	if len(e.requests()) != 2 {
		t.Fatalf("requests after the window = %d", len(e.requests()))
	}
	if r, _ := e.lookup(f, segments.SourceTheIntroDB); r != "found" {
		t.Fatalf("lookup = %q", r)
	}
}

func TestWorkerBadProbeIsError(t *testing.T) {
	e := newEnv(t)
	e.onlyChapters()
	_, f := e.movie("Bad", 1, `{not json`, 1)
	e.wake()
	if r, _ := e.lookup(f, segments.SourceChapters); r != "error" {
		t.Fatalf("lookup = %q", r)
	}
}

func TestWorkerKeepsQueueOnError(t *testing.T) {
	e := newEnv(t)
	e.onlyTheIntroDB()
	item, _ := e.movie("A", 1, probeNoChapters, 2)
	e.w.Queue(item)
	ctx, cancel := context.WithCancel(e.ctx)
	cancel() // the work list cannot be read
	e.w.round(ctx)
	if st, _ := e.w.Status(e.ctx); st.Queued != 1 {
		t.Fatalf("queued after a failed round = %d", st.Queued)
	}
}
