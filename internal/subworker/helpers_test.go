package subworker

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/opensubtitles"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsync"
)

// Probe outputs: with an English text track (the reference), without
// subtitles, with an embedded Dutch text track, with a Dutch image track.
const (
	probeRef = `{"format":{"format_name":"matroska,webm","duration":"6000.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2,"tags":{"language":"eng"},"disposition":{"default":1}},
{"index":2,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng"}}]}`
	probeNoRef = `{"format":{"format_name":"matroska,webm","duration":"6000.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2}]}`
	probeNL = `{"format":{"format_name":"matroska,webm","duration":"6000.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"dut"}}]}`
	probeNLImage = `{"format":{"format_name":"matroska,webm","duration":"6000.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle","tags":{"language":"nld"}},
{"index":2,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng"}}]}`
	probe4K = `{"format":{"format_name":"matroska,webm","duration":"6000.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"hevc","width":3840,"height":2160,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng"}}]}`
)

// osProviderID is the provider id of OpenSubtitles.
const osProviderID = "opensubtitles"

// srt builds a subtitle whose cue texts start with mark (the fake syncer
// reads it).
func srt(mark string, n int) []byte {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%d\n00:%02d:%02d,000 --> 00:%02d:%02d,500\n%s line %d\n\n", i+1, i/60, i%60, i/60, i%60, mark, i)
	}
	return []byte(b.String())
}

// fakeSyncer judges a subtitle by the mark of its first cue: SYNC in
// sync, SHIFT corrected (+1 s), WRONG no match, SPARSE unchecked.
type fakeSyncer struct {
	mu       sync.Mutex
	calls    int
	onSync   func()                          // once, before judging
	override func(sub []cue) (outcome, bool) // a verdict instead of the mark's
	texts    []string                        // the first cue of each subtitle judged
	// audioCalls counts syncAudio calls.
	audioCalls int
}

func (f *fakeSyncer) sync(ref, sub []cue) outcome {
	f.mu.Lock()
	f.calls++
	hook := f.onSync
	f.onSync = nil
	if len(sub) > 0 {
		f.texts = append(f.texts, sub[0].Text)
	}
	over := f.override
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if over != nil {
		if o, ok := over(sub); ok {
			return o
		}
	}
	mark := ""
	if len(sub) > 0 {
		mark, _, _ = strings.Cut(sub[0].Text, " ")
	}
	switch mark {
	case "SYNC":
		return outcome{kind: inSync, score: 0.9, correction: `{"ratio":1,"offsetMs":0}`}
	case "SHIFT":
		out := make([]cue, len(sub))
		for i, c := range sub {
			out[i] = cue{Start: c.Start + time.Second, End: c.End + time.Second, Text: c.Text}
		}
		return outcome{kind: corrected, cues: out, score: 0.8, correction: `{"ratio":1,"offsetMs":1000}`}
	case "SPARSE":
		return outcome{kind: unchecked, reason: reasonSubtitleSparse}
	}
	return outcome{kind: noMatch, score: 0.1}
}

// syncAudio judges a subtitle by its mark like sync, the audio way: SYNC
// in sync, SHIFT corrected (+1 s), SPARSE unchecked; anything else is
// inconclusive (audio never rules a subtitle out).
func (f *fakeSyncer) syncAudio(speech []subsync.Interval, sub []cue) outcome {
	f.mu.Lock()
	f.audioCalls++
	f.mu.Unlock()
	mark := ""
	if len(sub) > 0 {
		mark, _, _ = strings.Cut(sub[0].Text, " ")
	}
	switch mark {
	case "SYNC":
		return outcome{kind: inSync, score: 0.6, correction: `{"method":"audio","ratio":1,"offsetMs":0}`}
	case "SHIFT":
		out := make([]cue, len(sub))
		for i, c := range sub {
			out[i] = cue{Start: c.Start + time.Second, End: c.End + time.Second, Text: c.Text}
		}
		return outcome{kind: corrected, cues: out, score: 0.5, correction: `{"method":"audio","ratio":1,"offsetMs":1000}`}
	case "SPARSE":
		return outcome{kind: unchecked, reason: reasonSubtitleSparse}
	}
	return outcome{kind: unchecked, reason: reasonAudioInconclusive}
}

type search struct {
	hash         string
	tmdb, parent int64
	season, ep   int
	langs        string
}

// fakeClient is OpenSubtitles: candidates per hash or TMDB id, files per
// id, a quota.
type fakeClient struct {
	mu        sync.Mutex
	byHash    map[string][]opensubtitles.Candidate
	byTMDB    map[int64][]opensubtitles.Candidate
	byParent  map[string][]opensubtitles.Candidate // "series/season/episode"
	files     map[int64][]byte
	linkErr   map[int64]error // the file host fails after /download counted
	remaining int
	searchErr error
	loginErr  error
	onSearch  func()
	searches  []search
	downloads []int64
	logins    []string
	passwords []string
}

func newFakeClient() *fakeClient {
	return &fakeClient{byHash: map[string][]opensubtitles.Candidate{}, byTMDB: map[int64][]opensubtitles.Candidate{},
		byParent: map[string][]opensubtitles.Candidate{}, files: map[int64][]byte{}, remaining: 20}
}

func (f *fakeClient) Login(ctx context.Context, user, pass string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logins = append(f.logins, user)
	f.passwords = append(f.passwords, pass)
	return f.loginErr
}

func (f *fakeClient) Search(ctx context.Context, q opensubtitles.Query) ([]opensubtitles.Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, search{q.MovieHash, q.TMDBID, q.ParentTMDBID, q.Season, q.Episode, strings.Join(q.Languages, ",")})
	if f.onSearch != nil {
		hook := f.onSearch
		f.onSearch = nil
		f.mu.Unlock()
		hook()
		f.mu.Lock()
	}
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	switch {
	case q.MovieHash != "":
		return f.byHash[q.MovieHash], nil
	case q.TMDBID > 0:
		return f.byTMDB[q.TMDBID], nil
	}
	return f.byParent[fmt.Sprintf("%d/%d/%d", q.ParentTMDBID, q.Season, q.Episode)], nil
}

func (f *fakeClient) Download(ctx context.Context, id int64) ([]byte, opensubtitles.Quota, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.remaining <= 0 {
		return nil, opensubtitles.Quota{}, opensubtitles.ErrQuota
	}
	f.downloads = append(f.downloads, id)
	f.remaining--
	q := opensubtitles.Quota{Remaining: f.remaining, Counted: true}
	if err := f.linkErr[id]; err != nil {
		return nil, q, err
	}
	b, ok := f.files[id]
	if !ok {
		return nil, q, fmt.Errorf("opensubtitles: download link status 404")
	}
	return b, q, nil
}

func (f *fakeClient) UserInfo(ctx context.Context) (opensubtitles.Quota, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return opensubtitles.Quota{Remaining: f.remaining}, nil
}

func (f *fakeClient) downloaded() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.downloads...)
}

func (f *fakeClient) searched() []search {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]search(nil), f.searches...)
}

func cand(id int64, lang string) opensubtitles.Candidate {
	return opensubtitles.Candidate{FileID: id, Language: lang}
}

// fakeProvider is a subtitle provider without fields or quota: candidates
// per language, files per ref, an error per Search call.
type fakeProvider struct {
	id         string
	mu         sync.Mutex
	cands      map[string][]subprovider.Candidate
	files      map[string][]byte
	searchErrs []error // the n-th Search returns the n-th error (nil: none)
	searches   []subprovider.Query
	downloads  []string
	downErrs   map[string]error // per ref: Download fails with it
	calls      *callLog         // shared by providers: "<id> search" per Search
}

// callLog is the log providers share, under its own lock.
type callLog struct {
	mu sync.Mutex
	l  []string
}

func (c *callLog) add(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.l = append(c.l, s)
}

func (c *callLog) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.l...)
}

func newFakeProvider(id string) *fakeProvider {
	return &fakeProvider{id: id, cands: map[string][]subprovider.Candidate{}, files: map[string][]byte{}}
}

func (f *fakeProvider) Info() subprovider.Info { return subprovider.Info{ID: f.id, Name: f.id} }
func (f *fakeProvider) Available() bool        { return true }

func (f *fakeProvider) Search(ctx context.Context, cfg subprovider.Config, q subprovider.Query) ([]subprovider.Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.searches)
	f.searches = append(f.searches, q)
	if f.calls != nil {
		f.calls.add(f.id + " search")
	}
	if n < len(f.searchErrs) && f.searchErrs[n] != nil {
		return nil, f.searchErrs[n]
	}
	return f.cands[q.Language], nil
}

func (f *fakeProvider) Download(ctx context.Context, cfg subprovider.Config, c subprovider.Candidate) ([]byte, subprovider.Quota, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads = append(f.downloads, c.Ref)
	if err := f.downErrs[c.Ref]; err != nil {
		return nil, subprovider.Quota{}, err
	}
	b, ok := f.files[c.Ref]
	if !ok {
		return nil, subprovider.Quota{}, fmt.Errorf("%s: no file %s", f.id, c.Ref)
	}
	return b, subprovider.Quota{}, nil
}

func (f *fakeProvider) Test(ctx context.Context, cfg subprovider.Config) (*int, error) {
	return nil, nil
}

func (f *fakeProvider) searched() []subprovider.Query {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]subprovider.Query(nil), f.searches...)
}

func (f *fakeProvider) downloaded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.downloads...)
}

// useProviders makes ps the worker's providers, all enabled, in this order.
func (e *env) useProviders(ps ...subprovider.Provider) {
	e.t.Helper()
	var l []string
	for _, p := range ps {
		l = append(l, `{"id":"`+p.Info().ID+`","enabled":true}`)
	}
	e.w.cfg.Providers = ps
	e.set("subtitle_providers", "["+strings.Join(l, ",")+"]")
}

type env struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	w        *Worker
	media    string
	config   string
	client   *fakeClient
	syncer   *fakeSyncer
	now      time.Time
	extracts int
	extErr   error
	// speeches counts Speech calls (useSpeech); speechErr fails them.
	speeches  int
	speechErr error
	events    *events.Log
	lib       int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, ctx: context.Background(), db: d, media: t.TempDir(), config: t.TempDir(),
		client: newFakeClient(), syncer: &fakeSyncer{}, now: time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)}
	e.events = events.New(d, func() time.Time { return e.now })
	r, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, e.media)
	if err != nil {
		t.Fatal(err)
	}
	e.lib, _ = r.LastInsertId()
	e.set("subtitle_providers", `[{"id":"opensubtitles","enabled":true}]`)
	e.set("opensubtitles_username", "anna")
	e.set("opensubtitles_password", "secret")
	e.set("subtitle_languages", "nl")
	e.w = New(Config{DB: d, ConfigDir: e.config, Events: e.events, Location: time.UTC,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:       func() time.Time { return e.now },
		Providers: []subprovider.Provider{opensubtitles.ProviderFor(func() opensubtitles.API { return e.client }, true)},
		Hash:      func(p string) (string, error) { return "h:" + filepath.Base(p), nil },
		Extract: func(ctx context.Context, fileID int64, path string, index int) ([]byte, error) {
			e.extracts++
			if e.extErr != nil {
				return nil, e.extErr
			}
			return []byte("WEBVTT\n\n" + strings.ReplaceAll(string(srt("REF", 30)), ",", ".")), nil
		},
	})
	e.w.sync = e.syncer
	return e
}

// useSpeech gives the worker speech detection (off in newEnv: without it
// a video without a reference stays unchecked, as before audio sync).
func (e *env) useSpeech() {
	e.w.cfg.Speech = func(ctx context.Context, fileID int64, path string, info probe.Info) ([]subsync.Interval, error) {
		e.speeches++
		if e.speechErr != nil {
			return nil, e.speechErr
		}
		return []subsync.Interval{{Start: time.Second, End: 600 * time.Second}}, nil
	}
}

func (e *env) set(k, v string) {
	e.t.Helper()
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) exec(q string, args ...any) sql.Result {
	e.t.Helper()
	r, err := e.db.Exec(q, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// movie adds a movie with one file (an empty video in the media folder).
func (e *env) movie(name string, tmdb int64, probe string, added int64) (itemID, fileID int64, path string) {
	e.t.Helper()
	r := e.exec(`INSERT INTO items(kind, library_id, title, tmdb_id, added_at) VALUES('movie', ?, ?, ?, ?)`, e.lib, name, tmdb, added)
	itemID, _ = r.LastInsertId()
	fileID, path = e.file(itemID, name+".mkv", probe)
	return
}

func (e *env) file(itemID int64, name, probe string) (int64, string) {
	e.t.Helper()
	path := filepath.Join(e.media, name)
	if err := os.WriteFile(path, []byte("video"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	r := e.exec(`INSERT INTO files(item_id, path, size, probe_json) VALUES(?, ?, 5, ?)`, itemID, path, probe)
	id, _ := r.LastInsertId()
	return id, path
}

// sidecar writes a sidecar file and records it as the scanner would.
func (e *env) sidecar(fileID int64, path, lang string, forced bool, data []byte) {
	e.t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		e.t.Fatal(err)
	}
	if err := subs.NewStore(e.db).SyncSidecars(e.ctx, fileID, []subs.Sidecar{{Path: path, Language: lang, Forced: forced}}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run() Stats {
	e.t.Helper()
	st, err := e.w.runAndRecord(e.ctx, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) subsOf(fileID int64) []subs.Subtitle {
	e.t.Helper()
	l, err := subs.NewStore(e.db).ForFile(e.ctx, fileID)
	if err != nil {
		e.t.Fatal(err)
	}
	return l
}

func (e *env) job(fileID int64, lang string) *job {
	e.t.Helper()
	js, err := e.w.jobs(e.ctx, []int64{fileID})
	if err != nil {
		e.t.Fatal(err)
	}
	return js[jobKey{fileID, lang}]
}

func sum(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func one(t *testing.T, l []subs.Subtitle, kind string) subs.Subtitle {
	t.Helper()
	var out []subs.Subtitle
	for _, s := range l {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	if len(out) != 1 {
		t.Fatalf("want one %s subtitle, got %+v", kind, l)
	}
	return out[0]
}

func (e *env) orphans() int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM subtitle_orphans`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}
