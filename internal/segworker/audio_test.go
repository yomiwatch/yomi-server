package segworker

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/audioseg"
	"github.com/yomiwatch/yomi-server/internal/fingerprint"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/segments"
)

// probeAudio: 1500 s with an audio track, probed with chapters, none there.
const probeAudio = `{"format":{"format_name":"matroska,webm","duration":"1500.0"},"streams":[
{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2}],"chapters":[]}`

var (
	audioDurS  = 1500.0
	audioIntro = 60.0 // the shared intro starts here in every episode…
	audioLenS  = 90.0 // …and is this long
)

// fakePrints makes the fingerprints of the files: noise per file with the
// same intro block pasted at audioIntro. It records the calls in order.
type fakePrints struct {
	mu     sync.Mutex
	calls  []int64
	fail   map[int64]bool
	silent map[int64]bool // no audio track: nil, nil
	onCall func(n int)    // after the nth call (from 1), when set
	block  []uint32
}

func newFakePrints() *fakePrints {
	r := rand.New(rand.NewSource(1))
	block := make([]uint32, int(audioLenS/fingerprint.Step))
	for i := range block {
		block[i] = r.Uint32()
	}
	return &fakePrints{fail: map[int64]bool{}, silent: map[int64]bool{}, block: block}
}

func (f *fakePrints) Print(_ context.Context, fileID int64, _ string, _ probe.Info) ([]uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fileID)
	if f.onCall != nil {
		f.onCall(len(f.calls))
	}
	if f.silent[fileID] {
		return nil, nil
	}
	if f.fail[fileID] {
		return nil, errors.New("ffmpeg failed")
	}
	r := rand.New(rand.NewSource(fileID + 100))
	out := make([]uint32, int(audioDurS/fingerprint.Step))
	for i := range out {
		out[i] = r.Uint32()
	}
	at := int(math.Round(audioIntro / fingerprint.Step))
	copy(out[at:], f.block)
	return out, nil
}

func (f *fakePrints) called() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakePrints) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

// audioEnv is an env with audio analysis available and a series: season 1
// with 3 episodes (s1), season 2 with 1 (s2).
type audioEnv struct {
	*env
	prints   *fakePrints
	seriesID int64
	season1  int64
	s1       []int64 // files of season 1
	s1Items  []int64
	s2       int64 // file of season 2
}

func newAudioEnv(t *testing.T) *audioEnv {
	t.Helper()
	e := newEnv(t)
	a := &audioEnv{env: e, prints: newFakePrints()}
	e.w.cfg.Print = a.prints.Print
	e.w.cfg.AudioAvailable = true
	a.seriesID, a.season1 = e.series("Show", 7, 1)
	for n := 1; n <= 3; n++ {
		item, f := e.episode(a.season1, 1, n, probeAudio, 10)
		a.s1, a.s1Items = append(a.s1, f), append(a.s1Items, item)
	}
	r := e.exec(`INSERT INTO items(kind, parent_id, library_id, title, season, added_at) VALUES('season', ?, ?, 'S2', 2, 1)`, a.seriesID, e.lib)
	season2, _ := r.LastInsertId()
	_, a.s2 = e.episode(season2, 2, 1, probeAudio, 10)
	return a
}

func TestAudioSeasonStored(t *testing.T) {
	a := newAudioEnv(t)
	a.wake()
	for i, f := range a.s1 {
		if r, at := a.lookup(f, segments.SourceAudio); r != "found" || at != a.now.Unix() {
			t.Fatalf("episode %d: lookup %q %d", i+1, r, at)
		}
		got := a.segs(f, segments.SourceAudio)
		if len(got) == 0 || got[0].kind != "intro" || !got[0].certain || math.Abs(got[0].start-audioIntro) > 1 ||
			got[0].end == nil || math.Abs(*got[0].end-audioIntro-audioLenS) > 2 {
			t.Fatalf("episode %d: segments %+v", i+1, got)
		}
	}
	if r, _ := a.lookup(a.s2, segments.SourceAudio); r != "not_found" {
		t.Fatalf("season 2: lookup %q", r)
	}
	if slices.Contains(a.prints.called(), a.s2) {
		t.Fatal("the only episode of season 2 was fingerprinted")
	}
	if ev := a.lastEvent(); ev == nil || ev.Data["found"].(float64) < 3 {
		t.Fatalf("event = %+v", ev)
	}
}

func TestAudioNotRepeated(t *testing.T) {
	a := newAudioEnv(t)
	a.wake()
	a.prints.reset()
	a.now = a.now.Add(time.Hour)
	a.wake()
	if c := a.prints.called(); len(c) != 0 {
		t.Fatalf("fingerprinted again: %v", c)
	}
}

func TestAudioNewEpisodeReanalysesSeason(t *testing.T) {
	a := newAudioEnv(t)
	a.wake()
	a.prints.reset()
	_, f := a.episode(a.season1, 1, 4, probeAudio, 20)
	a.wake()
	got := a.prints.called()
	slices.Sort(got)
	want := append(slices.Clone(a.s1), f)
	if !slices.Equal(got, want) {
		t.Fatalf("fingerprinted %v, want %v", got, want)
	}
	if r, _ := a.lookup(f, segments.SourceAudio); r != "found" {
		t.Fatalf("new episode: lookup %q", r)
	}
}

func TestAudioPrintErrorOthersStored(t *testing.T) {
	a := newAudioEnv(t)
	a.prints.fail[a.s1[1]] = true
	// A fourth episode, so the others keep two partners.
	_, f := a.episode(a.season1, 1, 4, probeAudio, 10)
	a.wake()
	if r, _ := a.lookup(a.s1[1], segments.SourceAudio); r != "error" {
		t.Fatalf("failing file: lookup %q", r)
	}
	for _, id := range []int64{a.s1[0], a.s1[2], f} {
		if r, _ := a.lookup(id, segments.SourceAudio); r != "found" {
			t.Fatalf("file %d: lookup %q", id, r)
		}
	}
	// Tried again after the error interval only.
	a.prints.reset()
	a.prints.fail = map[int64]bool{}
	a.now = a.now.Add(30 * time.Minute)
	a.wake()
	if c := a.prints.called(); len(c) != 0 {
		t.Fatalf("retried too soon: %v", c)
	}
	a.now = a.now.Add(31 * time.Minute)
	a.wake()
	if r, _ := a.lookup(a.s1[1], segments.SourceAudio); r != "found" {
		t.Fatalf("after the retry: lookup %q", r)
	}
}

func TestAudioWaitsWhileWatching(t *testing.T) {
	a := newAudioEnv(t)
	r := a.exec(`INSERT INTO profiles(name) VALUES('P')`)
	profile, _ := r.LastInsertId()
	a.exec(`INSERT INTO progress(profile_id, item_id, position_s, updated_at) VALUES(?, ?, 100, ?)`,
		profile, a.s1Items[0], a.now.Add(-10*time.Second).Unix())
	a.wake()
	if c := a.prints.called(); len(c) != 0 {
		t.Fatalf("fingerprinted while watching: %v", c)
	}
	if r, _ := a.lookup(a.s1[0], segments.SourceAudio); r != "" {
		t.Fatalf("lookup %q while watching", r)
	}
	a.now = a.now.Add(2 * time.Minute)
	a.wake()
	if r, _ := a.lookup(a.s1[0], segments.SourceAudio); r != "found" {
		t.Fatalf("after watching: lookup %q", r)
	}
}

func TestAudioUnavailableDoesNothing(t *testing.T) {
	a := newAudioEnv(t)
	a.w.cfg.AudioAvailable = false
	a.wake()
	if c := a.prints.called(); len(c) != 0 {
		t.Fatalf("fingerprinted: %v", c)
	}
	var n int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM segment_lookups WHERE source = 'audio'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("audio lookups = %d, %v", n, err)
	}
	st, err := a.w.Status(a.ctx)
	if err != nil || st.AudioAvailable {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func TestAudioSwitchedOff(t *testing.T) {
	a := newAudioEnv(t)
	a.set(segments.KeySources, `[{"id":"chapters","enabled":true},{"id":"theintrodb","enabled":true},{"id":"audio","enabled":false}]`)
	a.wake()
	if c := a.prints.called(); len(c) != 0 {
		t.Fatalf("fingerprinted: %v", c)
	}
}

func TestStatusAudioCounts(t *testing.T) {
	a := newAudioEnv(t)
	st, err := a.w.Status(a.ctx)
	if err != nil || !st.AudioAvailable || st.AudioChecked != 0 || st.AudioTotal != 4 {
		t.Fatalf("before: %+v, %v", st, err)
	}
	a.wake()
	st, err = a.w.Status(a.ctx)
	if err != nil || st.AudioChecked != 4 || st.AudioTotal != 4 {
		t.Fatalf("after: %+v, %v", st, err)
	}
}

func TestAudioQueuedSeasonFirst(t *testing.T) {
	a := newAudioEnv(t)
	// Another series, added later: without the queue it goes first.
	_, season := a.series("Newer", 8, 1)
	var newer []int64
	for n := 1; n <= 2; n++ {
		_, f := a.episode(season, 1, n, probeAudio, 50)
		newer = append(newer, f)
	}
	a.w.Queue(a.s1Items[2])
	a.wake()
	got := a.prints.called()
	if len(got) != 5 || !slices.Equal(got[:3], a.s1) {
		t.Fatalf("fingerprinted %v, want %v first", got, a.s1)
	}

	b := newAudioEnv(t)
	_, season = b.series("Newer", 8, 1)
	newer = nil
	for n := 1; n <= 2; n++ {
		_, f := b.episode(season, 1, n, probeAudio, 50)
		newer = append(newer, f)
	}
	b.wake()
	if got := b.prints.called(); len(got) != 5 || !slices.Equal(got[:2], newer) {
		t.Fatalf("without a queue: fingerprinted %v, want %v first", got, newer)
	}
}

func TestAudioPreviousSeasonsLastEpisode(t *testing.T) {
	a := newAudioEnv(t)
	var season2 int64
	if err := a.db.QueryRow(`SELECT id FROM items WHERE kind = 'season' AND season = 2`).Scan(&season2); err != nil {
		t.Fatal(err)
	}
	_, f := a.episode(season2, 2, 2, probeAudio, 10)
	a.wake()
	// Season 2 now has two files; its analysis also fingerprints the last
	// episode of season 1.
	got := a.prints.called()
	if !slices.Contains(got, a.s2) || !slices.Contains(got, f) {
		t.Fatalf("season 2 not fingerprinted: %v", got)
	}
	if n := len(slices.DeleteFunc(slices.Clone(got), func(id int64) bool { return id != a.s1[2] })); n != 2 {
		t.Fatalf("last episode of season 1 fingerprinted %d times: %v", n, got)
	}
}

// watchNow stores progress updated now: someone is watching.
func (a *audioEnv) watchNow() {
	a.t.Helper()
	r := a.exec(`INSERT INTO profiles(name) VALUES('P')`)
	profile, _ := r.LastInsertId()
	a.exec(`INSERT INTO progress(profile_id, item_id, position_s, updated_at) VALUES(?, ?, 100, ?)`,
		profile, a.s1Items[0], a.now.Unix())
}

func TestAudioNoTrackOthersStored(t *testing.T) {
	a := newAudioEnv(t)
	a.prints.silent[a.s1[1]] = true
	// A fourth episode, so the others keep two partners.
	_, f := a.episode(a.season1, 1, 4, probeAudio, 10)
	a.wake()
	if r, _ := a.lookup(a.s1[1], segments.SourceAudio); r != "not_found" {
		t.Fatalf("file without audio: lookup %q", r)
	}
	for _, id := range []int64{a.s1[0], a.s1[2], f} {
		if r, _ := a.lookup(id, segments.SourceAudio); r != "found" {
			t.Fatalf("file %d: lookup %q", id, r)
		}
	}
}

func TestAudioStopsWhenWatchingStarts(t *testing.T) {
	a := newAudioEnv(t)
	a.prints.onCall = func(n int) {
		if n == 2 {
			a.watchNow()
		}
	}
	a.wake()
	if c := a.prints.called(); len(c) != 2 || slices.Contains(c, a.s1[2]) {
		t.Fatalf("fingerprinted %v, want the first two only", c)
	}
	for _, f := range a.s1 {
		if r, _ := a.lookup(f, segments.SourceAudio); r != "" {
			t.Fatalf("file %d: lookup %q while watching", f, r)
		}
	}
	a.prints.onCall = nil
	a.now = a.now.Add(2 * time.Minute)
	a.wake()
	for _, f := range a.s1 {
		if r, _ := a.lookup(f, segments.SourceAudio); r != "found" {
			t.Fatalf("file %d: lookup %q after watching", f, r)
		}
	}
}

func TestAudioBeforeUsesItsAudioSegments(t *testing.T) {
	a := newAudioEnv(t)
	a.wake() // season 1 analysed; season 2 has one file
	var got *audioseg.Episode
	orig := analyse
	analyse = func(season []audioseg.Episode, before *audioseg.Episode) map[int64][]segments.Segment {
		if before != nil {
			b := *before
			got = &b
		}
		return orig(season, before)
	}
	t.Cleanup(func() { analyse = orig })
	var season2 int64
	if err := a.db.QueryRow(`SELECT id FROM items WHERE kind = 'season' AND season = 2`).Scan(&season2); err != nil {
		t.Fatal(err)
	}
	a.episode(season2, 2, 2, probeAudio, 10)
	a.wake()
	if got == nil || got.FileID != a.s1[2] {
		t.Fatalf("before = %+v", got)
	}
	if got.Intro == nil || math.Abs(got.Intro.StartS-audioIntro) > 1 {
		t.Fatalf("before's intro = %+v", got.Intro)
	}
	found := false
	for _, sp := range got.Skip {
		found = found || math.Abs(sp.StartS-audioIntro) <= 1
	}
	if !found {
		t.Fatalf("before's skip = %+v", got.Skip)
	}
}

// A season whose episodes have a certain intro and certain credits (but no
// recap) waits behind a season lacking them, though it was added later.
func TestAudioSeasonsWithGapsFirst(t *testing.T) {
	a := newAudioEnv(t)
	_, season := a.series("Newer", 8, 1)
	for n := 1; n <= 2; n++ {
		_, f := a.episode(season, 1, n, probeAudio, 50)
		a.exec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain) VALUES(?, 'chapters', 'intro', 0, 60, 1),
			(?, 'chapters', 'credits', 1400, NULL, 1)`, f, f)
		a.exec(`INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, 'chapters', ?, 'found')`, f, a.now.Unix())
	}
	a.wake()
	if got := a.prints.called(); len(got) != 5 || !slices.Equal(got[:3], a.s1) {
		t.Fatalf("fingerprinted %v, want %v first", got, a.s1)
	}
}

func TestAudioBadProbeNotMarkedWhileWatching(t *testing.T) {
	a := newAudioEnv(t)
	a.exec(`UPDATE files SET probe_json = '{' WHERE id = ?`, a.s1[0])
	a.watchNow()
	a.wake()
	if r, _ := a.lookup(a.s1[0], segments.SourceAudio); r != "" {
		t.Fatalf("lookup %q while watching", r)
	}
	a.now = a.now.Add(2 * time.Minute)
	a.wake()
	if r, _ := a.lookup(a.s1[0], segments.SourceAudio); r != "error" {
		t.Fatalf("lookup %q after watching", r)
	}
}

// Stored credits count to the end of the file and a stored preview is
// skipped: a "next time" preview holds the next episode's audio.
func TestAudioSkipHoldsPreviewAndCreditsToEnd(t *testing.T) {
	a := newAudioEnv(t)
	f := a.s1[0]
	a.exec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain) VALUES(?, 'chapters', 'credits', 1300, 1400, 1),
		(?, 'chapters', 'preview', 1420, 1480, 1)`, f, f)
	a.exec(`INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, 'chapters', ?, 'found')`, f, a.now.Unix())
	var got []audioseg.Span
	orig := analyse
	analyse = func(season []audioseg.Episode, before *audioseg.Episode) map[int64][]segments.Segment {
		for _, ep := range season {
			if ep.FileID == f {
				got = slices.Clone(ep.Skip)
			}
		}
		return orig(season, before)
	}
	t.Cleanup(func() { analyse = orig })
	a.wake()
	has := func(s, e float64) bool {
		return slices.ContainsFunc(got, func(sp audioseg.Span) bool {
			return math.Abs(sp.StartS-s) < 0.01 && math.Abs(sp.EndS-e) < 0.01
		})
	}
	if !has(1300, audioDurS) || !has(1420, 1480) {
		t.Fatalf("skip = %+v, want credits 1300 to the end and the preview", got)
	}
}

// An item queued while a season is analysed gets its per-file lookups
// before the season goes on: the season stops, nothing of it is stored.
func TestAudioSeasonYieldsToQueue(t *testing.T) {
	a := newAudioEnv(t)
	var movie int64
	seen := map[int]string{} // the movie's chapters lookup at each print call
	a.prints.onCall = func(n int) {
		if n == 1 {
			item, f := a.movie("Queued", 0, probeAudio, 99)
			movie = f
			a.w.Queue(item)
			return
		}
		r, _ := a.lookup(movie, segments.SourceChapters)
		seen[n] = r
	}
	a.wake()
	if c := a.prints.called(); len(c) != 1 {
		t.Fatalf("fingerprinted %v, want the season to stop after the first file", c)
	}
	for _, f := range a.s1 {
		if r, _ := a.lookup(f, segments.SourceAudio); r != "" {
			t.Fatalf("file %d: lookup %q of a stopped season", f, r)
		}
	}
	a.wake()
	if r := seen[2]; r != "not_found" {
		t.Fatalf("queued movie lookup %q when the season went on, want it done first", r)
	}
	for _, f := range a.s1 {
		if r, _ := a.lookup(f, segments.SourceAudio); r != "found" {
			t.Fatalf("file %d: lookup %q", f, r)
		}
	}
}

// The audio budget is checked per file: a season stops when it is spent,
// and the next wake goes on.
func TestAudioSeasonStopsAtBudget(t *testing.T) {
	a := newAudioEnv(t)
	a.prints.onCall = func(n int) {
		if n == 1 {
			a.now = a.now.Add(audioBudget + time.Second)
		}
	}
	a.wake()
	if c := a.prints.called(); len(c) != 1 {
		t.Fatalf("fingerprinted %v, want the season to stop after the first file", c)
	}
	if r, _ := a.lookup(a.s1[0], segments.SourceAudio); r != "" {
		t.Fatalf("lookup %q of a stopped season", r)
	}
	a.prints.onCall = nil
	a.wake()
	for _, f := range a.s1 {
		if r, _ := a.lookup(f, segments.SourceAudio); r != "found" {
			t.Fatalf("file %d: lookup %q in the next wake", f, r)
		}
	}
}

// When the only due files of a season are error retries, only their print
// is retried; the season runs again only when one succeeds.
func TestAudioRetryOnlyFailedPrint(t *testing.T) {
	a := newAudioEnv(t)
	a.prints.fail[a.s1[1]] = true
	_, f := a.episode(a.season1, 1, 4, probeAudio, 10)
	a.wake()
	first := a.now.Unix()
	a.prints.reset()
	a.now = a.now.Add(61 * time.Minute)
	a.wake()
	if c := a.prints.called(); !slices.Equal(c, []int64{a.s1[1]}) {
		t.Fatalf("fingerprinted %v, want only the failing file", c)
	}
	if r, at := a.lookup(a.s1[1], segments.SourceAudio); r != "error" || at != a.now.Unix() {
		t.Fatalf("failing file: lookup %q at %d, want error now", r, at)
	}
	for _, id := range []int64{a.s1[0], a.s1[2], f} {
		if r, at := a.lookup(id, segments.SourceAudio); r != "found" || at != first {
			t.Fatalf("file %d: lookup %q at %d, want untouched", id, r, at)
		}
	}
	a.prints.reset()
	a.prints.fail = map[int64]bool{}
	a.now = a.now.Add(61 * time.Minute)
	a.wake()
	if c := a.prints.called(); len(c) != 4 {
		t.Fatalf("fingerprinted %v, want the whole season", c)
	}
	if r, _ := a.lookup(a.s1[1], segments.SourceAudio); r != "found" {
		t.Fatalf("after the retry: lookup %q", r)
	}
	if ev := a.lastEvent(); ev == nil || ev.Data["found"].(float64) != 1 {
		t.Fatalf("event = %+v, want 1 found (the retried file)", ev)
	}
}

// Only the files whose lookup was due count in the run's numbers.
func TestAudioCountsOnlyDueFiles(t *testing.T) {
	a := newAudioEnv(t)
	a.wake()
	a.now = a.now.Add(time.Minute)
	a.episode(a.season1, 1, 4, probeAudio, 20)
	a.wake()
	if ev := a.lastEvent(); ev == nil || ev.Data["found"].(float64) != 1 {
		t.Fatalf("event = %+v, want 1 found", ev)
	}
}

// A running fingerprint stops when someone starts watching; the file is
// not marked and the next wake retries it.
func TestAudioPrintCancelledWhenWatching(t *testing.T) {
	a := newAudioEnv(t)
	orig := watchEvery
	watchEvery = 10 * time.Millisecond
	t.Cleanup(func() { watchEvery = orig })
	blocked := false
	a.w.cfg.Print = func(ctx context.Context, fileID int64, path string, info probe.Info) ([]uint32, error) {
		if blocked {
			return a.prints.Print(ctx, fileID, path, info)
		}
		blocked = true
		a.watchNow()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			return nil, errors.New("not cancelled")
		}
	}
	a.wake()
	if r, _ := a.lookup(a.s1[0], segments.SourceAudio); r != "" {
		t.Fatalf("lookup %q of a cancelled fingerprint", r)
	}
	if c := a.prints.called(); len(c) != 0 {
		t.Fatalf("fingerprinted %v while watching", c)
	}
	a.now = a.now.Add(2 * time.Minute)
	a.wake()
	for _, f := range a.s1 {
		if r, _ := a.lookup(f, segments.SourceAudio); r != "found" {
			t.Fatalf("file %d: lookup %q after watching", f, r)
		}
	}
}

// Within a series the earlier season goes first, also when a later one
// lacks segments and the earlier one does not.
func TestAudioEarlierSeasonFirst(t *testing.T) {
	a := newAudioEnv(t)
	var season2 int64
	if err := a.db.QueryRow(`SELECT id FROM items WHERE kind = 'season' AND season = 2`).Scan(&season2); err != nil {
		t.Fatal(err)
	}
	_, f := a.episode(season2, 2, 2, probeAudio, 30)
	for _, id := range a.s1 {
		a.exec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain) VALUES(?, 'chapters', 'intro', 0, 60, 1),
			(?, 'chapters', 'credits', 1400, NULL, 1)`, id, id)
		a.exec(`INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, 'chapters', ?, 'found')`, id, a.now.Unix())
	}
	a.wake()
	got := a.prints.called()
	if len(got) < 3 || !slices.Equal(got[:3], a.s1) {
		t.Fatalf("fingerprinted %v, want season 1 %v first (season 2 has %d, %d)", got, a.s1, a.s2, f)
	}
}
