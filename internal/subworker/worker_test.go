package subworker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/opensubtitles"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
	"github.com/yomiwatch/yomi-server/internal/subsync"
)

func TestWorkListRules(t *testing.T) {
	e := newEnv(t)
	_, _, _ = e.movie("Embedded", 1, probeNL, 100) // embedded Dutch text track: covered
	_, fSide, pSide := e.movie("Sidecar", 2, probeRef, 200)
	e.sidecar(fSide, filepath.Join(e.media, "Sidecar.nl.srt"), "nl", false, srt("SYNC", 30))
	_, fForced, _ := e.movie("Forced", 3, probeRef, 300) // forced only: still searched
	e.sidecar(fForced, filepath.Join(e.media, "Forced.nl.forced.srt"), "nl", true, srt("SYNC", 30))
	_, _, pImage := e.movie("Image", 4, probeNLImage, 400) // a Dutch image track does not count
	_, fBack, _ := e.movie("BackedOff", 5, probeRef, 500)
	e.exec(`INSERT INTO subtitle_jobs(file_id, language, next_try) VALUES(?, 'nl', ?)`, fBack, e.now.Add(time.Hour).Unix())
	_, fOut, pOut := e.movie("OutOfSync", 6, probeRef, 50)
	e.sidecar(fOut, filepath.Join(e.media, "OutOfSync.nl.srt"), "nl", false, srt("WRONG", 30))
	// Two versions: only the played (widest) file is searched.
	vi, _, _ := e.movie("Versions", 7, probeRef, 600)
	_, p4K := e.file(vi, "Versions.2160p.mkv", probe4K)

	st := e.run()
	var hashes []string
	for _, s := range e.client.searched() {
		if s.hash != "" {
			hashes = append(hashes, s.hash)
		}
		if s.langs != "nl" {
			t.Errorf("languages %q", s.langs)
		}
	}
	want := []string{"h:" + filepath.Base(p4K), "h:" + filepath.Base(pImage), "h:Forced.mkv", "h:" + filepath.Base(pOut)}
	if !reflect.DeepEqual(hashes, want) {
		t.Errorf("searched %v, want %v (newest first; not %s)", hashes, want, pSide)
	}
	if st.Checked != 2 || st.OutOfSync != 1 || st.NotFound != 4 {
		t.Errorf("stats %+v", st)
	}
	if s := one(t, e.subsOf(fSide), "sidecar"); s.Status != "in_sync" || s.CheckedMtime == 0 || s.Score == nil {
		t.Errorf("sidecar %+v", s)
	}
	if s := one(t, e.subsOf(fForced), "sidecar"); s.Status != "unchecked" || s.CheckedMtime != 0 {
		t.Errorf("forced sidecar is not checked: %+v", s)
	}
	// TMDB search after an empty hash search.
	if !slices.ContainsFunc(e.client.searched(), func(s search) bool { return s.tmdb == 3 }) {
		t.Error("no TMDB search for Forced")
	}
	// Back-off now set for the ones that got nothing.
	if j := e.job(fForced, "nl"); j == nil || j.result != "not_found" || j.nextTry != e.now.Add(backOff).Unix() || j.tries != 1 {
		t.Errorf("job %+v", j)
	}
}

func TestDownloadNextToVideo(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 438631, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(11, "en"), cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	st := e.run()
	if st.Found != 1 || st.Stopped != "" {
		t.Fatalf("stats %+v", st)
	}
	if d := e.client.downloaded(); !reflect.DeepEqual(d, []int64{12}) {
		t.Errorf("downloaded %v (the English candidate must be skipped)", d)
	}
	s := one(t, e.subsOf(f), "download")
	want := filepath.Join(filepath.Dir(p), "Dune.nl.srt")
	if s.Path != want || !s.WrittenByYomi || s.Status != "in_sync" || s.Provider != "opensubtitles" || s.ProviderRef != "12" || s.Language != "nl" {
		t.Errorf("record %+v", s)
	}
	if b, _ := os.ReadFile(want); string(b) != string(srt("SYNC", 30)) {
		t.Errorf("file %q", b)
	}
	if j := e.job(f, "nl"); j.result != "found" || j.nextTry != 0 {
		t.Errorf("job %+v", j)
	}
	// Covered now: the next run does not search.
	n := len(e.client.searched())
	e.run()
	if len(e.client.searched()) != n {
		t.Error("searched again")
	}
	// The run was recorded.
	evs, _ := e.events.List(e.ctx, 10)
	if len(evs) != 1 || evs[0].Kind != "subtitles_run" || evs[0].Data["found"] != float64(1) {
		t.Errorf("events %+v", evs)
	}
}

func TestCorrectedDownloadIsWrittenCorrected(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SHIFT", 30)
	e.run()
	s := one(t, e.subsOf(f), "download")
	b, _ := os.ReadFile(s.Path)
	if s.Status != "in_sync" || s.Correction == "" || !strings.Contains(string(b), "00:00:01,000 --> 00:00:01,500") {
		t.Errorf("record %+v file %q", s, b)
	}
}

func TestReadOnlyMediaGoesToConfigDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	os.Chmod(e.media, 0o555)
	t.Cleanup(func() { os.Chmod(e.media, 0o755) })
	e.run()
	s := one(t, e.subsOf(f), "download")
	if want := filepath.Join(e.config, "subtitles", strconv.FormatInt(f, 10), "nl.srt"); s.Path != want {
		t.Errorf("path %s, want %s", s.Path, want)
	}
	if _, err := os.Stat(s.Path); err != nil {
		t.Error(err)
	}
}

func TestNeverOverwriteAForeignFile(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	// Bazarr's file, not scanned yet (no record): must stay byte-identical.
	foreign := filepath.Join(filepath.Dir(p), "Dune.nl.srt")
	os.WriteFile(foreign, []byte("bazarr\n"), 0o644)
	before := sum(t, foreign)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	e.run()
	if sum(t, foreign) != before {
		t.Fatal("foreign file changed")
	}
	// The failed attempt next to the video must not leave an orphan
	// that a sweep would remove.
	if err := e.w.sweepOrphans(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.run()
	if sum(t, foreign) != before {
		t.Fatal("foreign file removed or changed by the sweep")
	}
	if n := e.orphans(); n != 0 {
		t.Errorf("%d orphans", n)
	}
	s := one(t, e.subsOf(f), "download")
	if filepath.Dir(s.Path) != filepath.Join(e.config, "subtitles", strconv.FormatInt(f, 10)) {
		t.Errorf("stored at %s", s.Path)
	}
}

func TestCorrectedCopyOfASidecar(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	side := filepath.Join(filepath.Dir(p), "Dune.nl.srt")
	e.sidecar(f, side, "nl", false, srt("SHIFT", 30))
	before := sum(t, side)
	st := e.run()
	if st.Checked != 1 || st.Corrected != 1 || len(e.client.searched()) != 0 {
		t.Fatalf("stats %+v searches %v", st, e.client.searched())
	}
	if sum(t, side) != before {
		t.Fatal("the sidecar was modified")
	}
	l := e.subsOf(f)
	orig, cp := one(t, l, "sidecar"), one(t, l, "corrected")
	if orig.Status != "corrected" || orig.CheckedMtime == 0 {
		t.Errorf("origin %+v", orig)
	}
	if cp.OriginID == nil || *cp.OriginID != orig.ID || !cp.WrittenByYomi || cp.Status != "in_sync" ||
		filepath.Dir(cp.Path) != filepath.Join(e.config, "subtitles", strconv.FormatInt(f, 10)) {
		t.Errorf("copy %+v", cp)
	}
	// Checked once per file version.
	calls := e.syncer.calls
	e.run()
	if e.syncer.calls != calls {
		t.Error("checked again without a change")
	}
	// The sidecar is deleted: its copy is an orphan and goes in the next
	// run's cleanup.
	os.Remove(side)
	if err := e.w.store.SyncSidecars(e.ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	e.run()
	if _, err := os.Stat(cp.Path); !os.IsNotExist(err) {
		t.Errorf("orphaned copy still there: %v", err)
	}
	if l := e.subsOf(f); len(l) != 0 {
		t.Errorf("records %+v", l)
	}
}

func TestSidecarRecheckedAfterChange(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	side := filepath.Join(filepath.Dir(p), "Dune.nl.srt")
	write := func(data []byte, at time.Time) {
		os.WriteFile(side, data, 0o644)
		os.Chtimes(side, at, at)
		if err := e.w.store.SyncSidecars(e.ctx, f, []subs.Sidecar{{Path: side, Language: "nl"}}); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Unix(1_700_000_000, 0)
	write(srt("SHIFT", 30), t0)
	e.run()
	cp := one(t, e.subsOf(f), "corrected")
	if s := one(t, e.subsOf(f), "sidecar"); s.CheckedMtime != t0.Unix() {
		t.Fatalf("checked_mtime %d", s.CheckedMtime)
	}
	// Changed on disk: the scan resets it, the next run checks it again
	// and the old copy goes.
	write(srt("SYNC", 30), t0.Add(time.Hour))
	e.run()
	l := e.subsOf(f)
	if s := one(t, l, "sidecar"); s.Status != "in_sync" || s.CheckedMtime != t0.Add(time.Hour).Unix() {
		t.Errorf("sidecar %+v", s)
	}
	if slices.ContainsFunc(l, func(s subs.Subtitle) bool { return s.Kind == "corrected" }) {
		t.Errorf("old copy kept: %+v", l)
	}
	if _, err := os.Stat(cp.Path); !os.IsNotExist(err) {
		t.Error("old copy file kept")
	}
}

func TestOutOfSyncSidecarGetsADownload(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	side := filepath.Join(filepath.Dir(p), "Dune.nl.srt")
	e.sidecar(f, side, "nl", false, srt("WRONG", 30))
	before := sum(t, side)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	st := e.run()
	if st.OutOfSync != 1 || st.Found != 1 {
		t.Fatalf("stats %+v", st)
	}
	l := e.subsOf(f)
	if s := one(t, l, "sidecar"); s.Status != "out_of_sync" {
		t.Errorf("sidecar %+v", s)
	}
	// The sidecar has the name: the download goes to Yomi's folder.
	if d := one(t, l, "download"); filepath.Dir(d.Path) != filepath.Join(e.config, "subtitles", strconv.FormatInt(f, 10)) {
		t.Errorf("download at %s", d.Path)
	}
	if sum(t, side) != before {
		t.Fatal("sidecar modified")
	}
}

func TestNoReferenceStoresUnchecked(t *testing.T) {
	e := newEnv(t)
	_, f1, p1 := e.movie("A", 1, probeNoRef, 2)
	e.sidecar(f1, filepath.Join(filepath.Dir(p1), "A.nl.srt"), "nl", false, srt("WRONG", 30))
	_, f2, _ := e.movie("B", 2, probeNoRef, 1)
	e.client.byHash["h:B.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("WRONG", 30) // not judged: no reference
	e.run()
	if s := one(t, e.subsOf(f1), "sidecar"); s.Status != "unchecked" || s.CheckedMtime == 0 {
		t.Errorf("sidecar %+v", s)
	}
	if s := one(t, e.subsOf(f2), "download"); s.Status != "unchecked" || s.Score != nil {
		t.Errorf("download %+v", s)
	}
	if e.syncer.calls != 0 || e.extracts != 0 {
		t.Errorf("synced %d, extracted %d", e.syncer.calls, e.extracts)
	}
}

func TestRejectedCandidateSkipped(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.exec(`INSERT INTO subtitle_jobs(file_id, language, rejected) VALUES(?, 'nl', '["opensubtitles:101"]')`, f)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(101, "nl"), cand(102, "nl")}
	e.client.files[101] = srt("SYNC", 30)
	e.client.files[102] = srt("SYNC", 30)
	e.run()
	if d := e.client.downloaded(); !reflect.DeepEqual(d, []int64{102}) {
		t.Errorf("downloaded %v", d)
	}
}

func TestThreeDownloadsPerItemThenBackOff(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.byTMDB[1] = []opensubtitles.Candidate{cand(2, "nl"), cand(3, "nl"), cand(4, "nl"), cand(5, "nl")}
	for i := int64(1); i <= 5; i++ {
		e.client.files[i] = srt("WRONG", 30)
	}
	st := e.run()
	if d := e.client.downloaded(); !reflect.DeepEqual(d, []int64{1, 2, 3}) {
		t.Fatalf("downloaded %v", d)
	}
	j := e.job(f, "nl")
	if st.NotFound != 1 || j.result != "no_match" || j.nextTry != e.now.Add(backOff).Unix() || !reflect.DeepEqual(j.rejected, []string{"opensubtitles:1", "opensubtitles:2", "opensubtitles:3"}) {
		t.Fatalf("stats %+v job %+v", st, j)
	}
	if s := e.subsOf(f); len(s) != 0 {
		t.Errorf("a rejected candidate was stored: %+v", s)
	}
	e.now = e.now.Add(24 * time.Hour)
	e.run()
	if len(e.client.downloaded()) != 3 {
		t.Fatal("searched during the back-off")
	}
	e.now = e.now.Add(7 * 24 * time.Hour)
	e.run()
	if d := e.client.downloaded(); !reflect.DeepEqual(d, []int64{1, 2, 3, 4, 5}) {
		t.Errorf("after the back-off: %v", d)
	}
}

func TestQuotaStopsTheRunAndItResumes(t *testing.T) {
	e := newEnv(t)
	_, fA, _ := e.movie("A", 1, probeRef, 2)
	_, fB, _ := e.movie("B", 2, probeRef, 1)
	e.client.byHash["h:A.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.byHash["h:B.mkv"] = []opensubtitles.Candidate{cand(2, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.client.files[2] = srt("SYNC", 30)
	e.client.remaining = 0
	st := e.run()
	if st.Stopped != stopQuota || st.Found != 0 || len(e.client.searched()) != 1 {
		t.Fatalf("stats %+v searches %v", st, e.client.searched())
	}
	if j := e.job(fA, "nl"); j.nextTry != 0 || j.result != "waiting_for_quota" {
		t.Errorf("no back-off on quota: %+v", j)
	}
	evs, _ := e.events.List(e.ctx, 1)
	if len(evs) == 0 || evs[0].Data["stopped"] != "quota" {
		t.Errorf("events %+v", evs)
	}
	e.client.remaining = 20
	e.now = e.now.Add(12 * time.Hour)
	if st := e.run(); st.Found != 2 {
		t.Fatalf("resume: %+v", st)
	}
	_ = fB
	q := e.w.quota(e.ctx, osProviderID)
	if q.Downloaded != 2 || q.Remaining == nil || *q.Remaining != 18 {
		t.Errorf("quota %+v", q)
	}
}

func TestNetworkAndLoginFailuresStopTheRun(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("A", 1, probeRef, 2)
	e.movie("B", 2, probeRef, 1)
	e.client.searchErr = opensubtitles.ErrUnavailable
	st := e.run()
	if st.Stopped != stopUnavailable || len(e.client.searched()) != 1 {
		t.Fatalf("stats %+v searches %d", st, len(e.client.searched()))
	}
	if j := e.job(f, "nl"); j.nextTry != 0 || j.tries != 0 {
		t.Errorf("no back-off on network trouble: %+v", j)
	}
	e.client.searchErr = nil
	e.set("opensubtitles_password", "changed") // a new login
	e.client.loginErr = opensubtitles.ErrUnauthorized
	if st := e.run(); st.Stopped != stopUnauthorized {
		t.Fatalf("stats %+v", st)
	}
}

// A login that fails for another reason (a bad response) skips
// OpenSubtitles for the run: the shared API key is not hammered per file.
func TestLoginOtherErrorSkipsProvider(t *testing.T) {
	e := newEnv(t)
	e.movie("A", 1, probeRef, 2)
	e.movie("B", 2, probeRef, 1)
	e.client.loginErr = errors.New("opensubtitles: bad login response")
	st := e.run()
	if len(e.client.logins) != 1 {
		t.Errorf("logins %v, want one", e.client.logins)
	}
	want := []Skip{{Provider: "opensubtitles", Name: "OpenSubtitles.com", Reason: stopUnavailable}}
	if st.Stopped != stopUnavailable || !reflect.DeepEqual(st.Skipped, want) {
		t.Errorf("stats %+v", st)
	}
}

func TestStorageFailureFailsTheJobNotTheServer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	os.Chmod(e.media, 0o555)
	os.Chmod(e.config, 0o555)
	t.Cleanup(func() { os.Chmod(e.media, 0o755); os.Chmod(e.config, 0o755) })
	st := e.run()
	if st.Stopped != stopStorage {
		t.Fatalf("stats %+v", st)
	}
	if j := e.job(f, "nl"); j.result != "write_failed" || j.nextTry != e.now.Add(retryLater).Unix() {
		t.Errorf("job %+v", j)
	}
	if l := e.subsOf(f); len(l) != 0 {
		t.Errorf("records left: %+v", l)
	}
}

func TestReferencePreference(t *testing.T) {
	e := newEnv(t)
	_, _, _ = e.movie("X", 1, probeNLImage, 1)
	ts, err := e.w.targets(e.ctx, nil)
	if err != nil || len(ts) != 1 {
		t.Fatal(ts, err)
	}
	if tr, ok := referenceTrack(ts[0].file.Info); !ok || tr.Index != 2 {
		t.Errorf("reference %+v %v (the image track never is one)", tr, ok)
	}
}

func TestEpisodesSearchBySeries(t *testing.T) {
	e := newEnv(t)
	r := e.exec(`INSERT INTO items(kind, library_id, title, tmdb_id) VALUES('series', ?, 'Show', 900)`, e.lib)
	series, _ := r.LastInsertId()
	r = e.exec(`INSERT INTO items(kind, library_id, parent_id, season) VALUES('season', ?, ?, 2)`, e.lib, series)
	season, _ := r.LastInsertId()
	r = e.exec(`INSERT INTO items(kind, library_id, parent_id, season, episode, tmdb_id, added_at) VALUES('episode', ?, ?, 2, 5, 77, 1)`, e.lib, season)
	ep, _ := r.LastInsertId()
	f, _ := e.file(ep, "Show.S02E05.mkv", probeRef)
	e.client.byParent["900/2/5"] = []opensubtitles.Candidate{cand(5, "nl")}
	e.client.files[5] = srt("SYNC", 30)
	// Backed off, but SearchNow on the series ignores that.
	e.exec(`INSERT INTO subtitle_jobs(file_id, language, next_try) VALUES(?, 'nl', ?)`, f, e.now.Add(time.Hour).Unix())
	e.run()
	if len(e.client.searched()) != 0 {
		t.Fatal("searched during the back-off")
	}
	if err := e.w.SearchNow(e.ctx, series); err != nil {
		t.Fatal(err)
	}
	if st, err := e.w.Status(e.ctx); err != nil || st.Queued != 1 {
		t.Fatalf("queued = %d, %v", st.Queued, err)
	}
	e.w.drain(e.ctx)
	if st, _ := e.w.Status(e.ctx); st.Queued != 0 {
		t.Fatalf("queued after the run = %d", st.Queued)
	}
	s := e.client.searched()
	if len(s) != 2 || s[1].parent != 900 || s[1].season != 2 || s[1].ep != 5 || s[1].tmdb != 0 {
		t.Fatalf("searches %+v", s)
	}
	one(t, e.subsOf(f), "download")
}

func TestRejectDownloadTakesTheNextCandidate(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.client.files[2] = srt("SHIFT", 30)
	e.run()
	d := one(t, e.subsOf(f), "download")
	if err := e.w.Reject(e.ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Fatal("Yomi's file was not removed")
	}
	if j := e.job(f, "nl"); !slices.Contains(j.rejected, "opensubtitles:1") {
		t.Errorf("job %+v", j)
	}
	e.w.drain(e.ctx)
	d2 := one(t, e.subsOf(f), "download")
	if d2.ProviderRef != "2" || d2.Path != filepath.Join(filepath.Dir(p), "Dune.nl.srt") {
		t.Errorf("next %+v", d2)
	}
	if err := e.w.Reject(e.ctx, 99999); !errors.Is(err, subsettings.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

func TestRejectSidecarLeavesTheFile(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	side := filepath.Join(filepath.Dir(p), "Dune.nl.srt")
	e.sidecar(f, side, "nl", false, srt("SHIFT", 30))
	before := sum(t, side)
	e.run()
	l := e.subsOf(f)
	cp := one(t, l, "corrected")
	// Rejecting the corrected copy: copy gone, the original rejected.
	if err := e.w.Reject(e.ctx, cp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cp.Path); !os.IsNotExist(err) {
		t.Error("copy not removed")
	}
	if s := one(t, e.subsOf(f), "sidecar"); s.Status != "rejected" {
		t.Errorf("sidecar %+v", s)
	}
	if sum(t, side) != before {
		t.Fatal("sidecar touched")
	}
	// Rejecting a sidecar directly.
	_, f2, p2 := e.movie("Other", 2, probeRef, 1)
	side2 := filepath.Join(filepath.Dir(p2), "Other.nl.srt")
	e.sidecar(f2, side2, "nl", false, srt("SYNC", 30))
	b2 := sum(t, side2)
	if err := e.w.Reject(e.ctx, one(t, e.subsOf(f2), "sidecar").ID); err != nil {
		t.Fatal(err)
	}
	if s := one(t, e.subsOf(f2), "sidecar"); s.Status != "rejected" || sum(t, side2) != b2 {
		t.Errorf("sidecar %+v", s)
	}
}

func TestCleanupOfDeletedFiles(t *testing.T) {
	e := newEnv(t)
	item, f, _ := e.movie("Dune", 1, probeRef, 1)
	os.Chmod(e.media, 0o555) // so the download goes to the config dir
	t.Cleanup(func() { os.Chmod(e.media, 0o755) })
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.run()
	dir := filepath.Join(e.config, "subtitles", strconv.FormatInt(f, 10))
	if _, err := os.Stat(dir); err != nil {
		t.Skip("download went next to the video (running as root)")
	}
	e.exec(`DELETE FROM items WHERE id = ?`, item)
	e.run()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("folder of a deleted file still there: %v", err)
	}
}

// The fingerprint folders of the audio analysis go with their file, like the
// subtitle folders; the ones of existing files stay.
func TestCleanupOfFingerprintFolders(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	live := filepath.Join(e.config, "fingerprints", strconv.FormatInt(f, 10))
	gone := filepath.Join(e.config, "fingerprints", strconv.FormatInt(f+1000, 10))
	other := filepath.Join(e.config, "fingerprints", "notanumber")
	for _, d := range []string{live, gone, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(d, "fingerprint.bin"), []byte("x"), 0o644)
	}
	if err := e.w.cleanup(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Errorf("orphaned fingerprint folder still there: %v", err)
	}
	for _, d := range []string{live, other} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("folder removed: %v", err)
		}
	}
}

func TestOffWithoutProvider(t *testing.T) {
	e := newEnv(t)
	e.exec(`UPDATE settings SET value = '[{"id":"opensubtitles","enabled":false}]' WHERE key = 'subtitle_providers'`)
	if st, err := e.w.Status(e.ctx); err != nil || st.Enabled {
		t.Errorf("status %+v %v", st, err)
	}
	if err := e.w.SearchNow(e.ctx, 1); !errors.Is(err, subsettings.ErrOff) {
		t.Error(err)
	}
	if _, err := e.w.run(e.ctx, nil); !errors.Is(err, subsettings.ErrOff) {
		t.Error(err)
	}
}

func TestStatusAfterProviderTest(t *testing.T) {
	e := newEnv(t)
	st, err := e.w.Status(e.ctx)
	if err != nil || !st.Enabled || st.Remaining != nil || st.NextRun != time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("%+v %v", st, err)
	}
	e.client.remaining = 17
	rem, err := e.w.TestProvider(e.ctx, osProviderID, subprovider.Config{"username": "anna", "password": "secret"})
	if err != nil || rem == nil || *rem != 17 || !reflect.DeepEqual(e.client.logins, []string{"anna"}) {
		t.Fatalf("%v %v", rem, err)
	}
	if st, _ := e.w.Status(e.ctx); st.Remaining == nil || *st.Remaining != 17 {
		t.Errorf("%+v", st)
	}
}

func TestSchedule(t *testing.T) {
	e := newEnv(t)
	times := []string{"03:00", "15:00"}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 6, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		prev, now time.Time
		want      bool
	}{
		{at(2, 59), at(3, 0), true},
		{at(3, 0), at(3, 1), false},
		{at(4, 0), at(14, 0), false},
		{at(14, 59), at(15, 0), true},
		{at(23, 59), at(23, 59).Add(2 * time.Minute), false},
		{at(23, 0), at(23, 0).Add(5 * time.Hour), true}, // 03:00 the next day
	} {
		if got := e.w.due(times, c.prev, c.now); got != c.want {
			t.Errorf("due(%v, %v) = %v", c.prev, c.now, got)
		}
	}
	if n := e.w.nextRun(times, at(16, 0)); !n.Equal(at(3, 0).AddDate(0, 0, 1)) {
		t.Errorf("next %v", n)
	}
	// A settings change counts from the next tick on.
	e.set("subtitle_times", "04:30")
	if !e.w.due(e.w.times(e.ctx), at(4, 29), at(4, 30)) || e.w.due(e.w.times(e.ctx), at(2, 59), at(3, 0)) {
		t.Error("new times not used")
	}
	// Local time of the configured location.
	ams, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skip(err)
	}
	e.w.loc = ams
	if n := e.w.nextRun([]string{"03:00"}, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)); !n.Equal(time.Date(2026, 12, 6, 2, 0, 0, 0, time.UTC)) {
		t.Errorf("Amsterdam 03:00 = %v", n.UTC())
	}
}

func TestOneRunAtATime(t *testing.T) {
	e := newEnv(t)
	first, _, _ := e.movie("Dune", 1, probeRef, 1)
	e.movie("Arrival", 2, probeRef, 2)
	e.w.mu.Lock()
	e.w.pendingAll = true
	e.w.mu.Unlock()
	e.w.queue([]int64{first})
	e.w.drain(e.ctx)
	// Both pending runs happened, one after the other: the asked-for
	// movie first, then the full run (Dune is backed off by then).
	s := e.client.searched()
	if len(s) != 4 || s[0].hash != "h:Dune.mkv" || s[2].hash != "h:Arrival.mkv" {
		t.Errorf("searches %+v", s)
	}
	e.w.mu.Lock()
	defer e.w.mu.Unlock()
	if e.w.running || e.w.pendingAll || len(e.w.pendingItems) != 0 {
		t.Error("state left behind")
	}
}

func TestDownloadNextToVideoGoesWithItsFile(t *testing.T) {
	e := newEnv(t)
	item, f, p := e.movie("Dune", 1, probeRef, 1)
	foreign := filepath.Join(filepath.Dir(p), "Dune.en.srt")
	e.sidecar(f, foreign, "en", false, srt("SYNC", 30))
	before := sum(t, foreign)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.run()
	d := one(t, e.subsOf(f), "download")
	if filepath.Dir(d.Path) != filepath.Dir(p) {
		t.Fatalf("stored at %s", d.Path)
	}
	// The scanner removes the movie: its records cascade away.
	e.exec(`DELETE FROM items WHERE id = ?`, item)
	if err := e.w.sweepOrphans(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Errorf("Yomi's download still there: %v", err)
	}
	if sum(t, foreign) != before {
		t.Fatal("foreign sidecar touched")
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM subtitle_orphans`).Scan(&n)
	if n != 0 {
		t.Errorf("%d orphans left", n)
	}
}

func TestReplacedOwnFileIsNotSwept(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	os.Chmod(e.media, 0o555)
	t.Cleanup(func() { os.Chmod(e.media, 0o755) })
	r := record{fileID: f, kind: "download", language: "nl", status: "in_sync",
		path: filepath.Join(e.w.subtitleDir(f), "nl.srt")}
	if _, err := e.w.storeOwn(e.ctx, r, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.w.storeOwn(e.ctx, r, []byte("two")); err != nil { // replaces its own
		t.Fatal(err)
	}
	if err := e.w.sweepOrphans(e.ctx); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(r.path); err != nil || string(b) != "two" {
		t.Errorf("replaced file: %q %v", b, err)
	}
}

func TestBrokenDownloadTriesTheNext(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.files[1] = []byte("<html>not a subtitle</html>") // subsync.ErrNoCues
	e.client.files[2] = srt("SYNC", 30)
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.ProviderRef != "2" {
		t.Errorf("stored %+v", d)
	}
	if j := e.job(f, "nl"); !slices.Contains(j.rejected, "opensubtitles:1") {
		t.Errorf("job %+v", j)
	}
}

// overwrite replaces a file like another tool would: new content, new mtime.
func overwrite(t *testing.T, path string, data []byte) [32]byte {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	os.Chtimes(path, later, later)
	return sum(t, path)
}

// downloaded stores a SYNC download for a new movie next to its video.
func (e *env) downloaded(name string) (item, file int64, d subs.Subtitle) {
	e.t.Helper()
	item, file, _ = e.movie(name, 1, probeRef, 1)
	id := int64(len(e.client.files) + 100)
	e.client.byHash["h:"+name+".mkv"] = []opensubtitles.Candidate{cand(id, "nl")}
	e.client.files[id] = srt("SYNC", 30)
	e.run()
	d = one(e.t, e.subsOf(file), "download")
	if d.Path != filepath.Join(e.media, name+".nl.srt") {
		e.t.Fatalf("stored at %s", d.Path)
	}
	return
}

func TestRejectLeavesAFileSomeoneElseReplaced(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	bazarr := overwrite(t, d.Path, []byte("bazarr\n"))
	if err := e.w.Reject(e.ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.w.sweepOrphans(e.ctx); err != nil {
		t.Fatal(err)
	}
	if sum(t, d.Path) != bazarr {
		t.Fatal("Bazarr's file removed")
	}
	for _, s := range e.subsOf(f) {
		if s.ID == d.ID {
			t.Errorf("rejected record kept: %+v", s)
		}
	}
	if n := e.orphans(); n != 0 {
		t.Errorf("%d orphans", n)
	}
}

func TestRejectRemovesAnUnchangedFileWithoutOrphan(t *testing.T) {
	e := newEnv(t)
	_, _, d := e.downloaded("Dune")
	if err := e.w.Reject(e.ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Error("Yomi's file kept")
	}
	if n := e.orphans(); n != 0 {
		t.Errorf("%d orphans", n)
	}
}

func TestReplacedDownloadBecomesASidecar(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	bazarr := overwrite(t, d.Path, srt("SHIFT", 30))
	e.run()
	l := e.subsOf(f)
	s := one(t, l, "sidecar")
	if s.ID != d.ID || s.WrittenByYomi || s.Status != "corrected" {
		t.Errorf("record %+v (must be checked like a sidecar)", s)
	}
	one(t, l, "corrected") // the check made a copy in Yomi's folder
	if sum(t, d.Path) != bazarr {
		t.Fatal("Bazarr's file changed")
	}
}

func TestSweepLeavesAReplacedFileOfADeletedVideo(t *testing.T) {
	e := newEnv(t)
	item, _, d := e.downloaded("Dune")
	bazarr := overwrite(t, d.Path, []byte("bazarr\n"))
	e.exec(`DELETE FROM items WHERE id = ?`, item)
	if err := e.w.sweepOrphans(e.ctx); err != nil {
		t.Fatal(err)
	}
	if sum(t, d.Path) != bazarr {
		t.Fatal("Bazarr's file removed")
	}
	if n := e.orphans(); n != 0 {
		t.Errorf("%d orphans", n)
	}
}

func TestChangedOwnFileIsNotReplaced(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	bazarr := overwrite(t, d.Path, []byte("bazarr\n"))
	ts, err := e.w.targets(e.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := record{kind: "download", language: "nl", status: "in_sync"}
	if _, err := e.w.storeDownload(e.ctx, ts[0], rec, srt("SYNC", 30)); err != nil {
		t.Fatal(err)
	}
	if sum(t, d.Path) != bazarr {
		t.Fatal("Bazarr's file replaced")
	}
	var inConfig bool
	for _, s := range e.subsOf(f) {
		inConfig = inConfig || filepath.Dir(s.Path) == e.w.subtitleDir(f)
	}
	if !inConfig {
		t.Error("the new download did not go to Yomi's folder")
	}
}

func TestReplacingOwnUnchangedFile(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	ts, _ := e.w.targets(e.ctx, nil)
	rec := record{kind: "download", language: "nl", status: "in_sync"}
	if _, err := e.w.storeDownload(e.ctx, ts[0], rec, srt("SYNC", 31)); err != nil {
		t.Fatal(err)
	}
	n := one(t, e.subsOf(f), "download")
	if n.Path != d.Path || n.ID == d.ID {
		t.Errorf("record %+v", n)
	}
	if b, _ := os.ReadFile(d.Path); string(b) != string(srt("SYNC", 31)) {
		t.Error("not replaced")
	}
	if err := e.w.sweepOrphans(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); err != nil {
		t.Error("the sweep removed the new file")
	}
}

func TestShutdownIsNotReported(t *testing.T) {
	e := newEnv(t)
	e.movie("Dune", 1, probeRef, 1)
	ctx, cancel := context.WithCancel(e.ctx)
	e.client.onSearch = cancel
	e.client.searchErr = context.Canceled
	st, _ := e.w.runAndRecord(ctx, nil)
	if st.Stopped != "" {
		t.Errorf("stats %+v", st)
	}
	if evs, _ := e.events.List(e.ctx, 10); len(evs) != 0 {
		t.Errorf("events %+v", evs)
	}
}

func TestAskedForItemsGoFirstDuringAFullRun(t *testing.T) {
	e := newEnv(t)
	e.movie("A", 1, probeRef, 3)
	e.movie("B", 2, probeRef, 2)
	asked, _, _ := e.movie("C", 3, probeRef, 1)
	e.client.onSearch = func() { e.w.queue([]int64{asked}) } // while A is searched
	e.run()
	var hashes []string
	for _, s := range e.client.searched() {
		if s.hash != "" {
			hashes = append(hashes, s.hash)
		}
	}
	if want := []string{"h:A.mkv", "h:C.mkv", "h:B.mkv"}; !reflect.DeepEqual(hashes, want) {
		t.Errorf("order %v, want %v", hashes, want)
	}
	if len(e.w.takePendingItems()) != 0 {
		t.Error("still pending")
	}
}

func TestLastDownloadOfTheQuotaStopsTheRun(t *testing.T) {
	e := newEnv(t)
	_, fA, _ := e.movie("A", 1, probeRef, 2)
	e.movie("B", 2, probeRef, 1)
	e.client.byHash["h:A.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.byHash["h:B.mkv"] = []opensubtitles.Candidate{cand(2, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.client.files[2] = srt("SYNC", 30)
	e.client.remaining = 1
	st := e.run()
	if st.Found != 1 || st.Stopped != stopQuota || len(e.client.searched()) != 1 {
		t.Fatalf("stats %+v searches %v", st, e.client.searched())
	}
	one(t, e.subsOf(fA), "download")
}

func TestQuotaDayIsUTC(t *testing.T) {
	e := newEnv(t)
	ams, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skip(err)
	}
	e.w.loc = ams
	e.now = time.Date(2026, 12, 6, 23, 30, 0, 0, time.UTC) // 00:30 on the 7th in Amsterdam
	e.w.noteQuota(e.ctx, osProviderID, subprovider.Quota{Remaining: 5}, true)
	if q := e.w.quota(e.ctx, osProviderID); q.Day != "2026-12-06" || q.Downloaded != 1 {
		t.Errorf("%+v", q)
	}
	e.now = time.Date(2026, 12, 7, 0, 30, 0, 0, time.UTC)
	if q := e.w.quota(e.ctx, osProviderID); q.Downloaded != 0 {
		t.Errorf("new UTC day: %+v", q)
	}
}

func TestSidecarCheckBacksOffWhenTheReferenceFails(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SYNC", 30))
	e.extErr = errors.New("ffmpeg failed")
	e.run()
	if e.extracts != 1 {
		t.Fatalf("extracts %d", e.extracts)
	}
	if j := e.job(f, "nl"); j == nil || j.result != "reference_failed" || j.nextTry != e.now.Add(retryLater).Unix() {
		t.Fatalf("job %+v", j)
	}
	e.now = e.now.Add(12 * time.Hour)
	e.run()
	if e.extracts != 1 {
		t.Error("tried again during the back-off")
	}
	e.extErr = nil
	e.now = e.now.Add(13 * time.Hour)
	e.run()
	if s := one(t, e.subsOf(f), "sidecar"); s.Status != "in_sync" {
		t.Errorf("after the back-off: %+v", s)
	}
}

// A sidecar the admin rejects while the run checks it stays rejected, and
// the copy made for it goes.
func TestRejectDuringTheCheckWins(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SHIFT", 30))
	id := one(t, e.subsOf(f), "sidecar").ID
	e.syncer.onSync = func() { e.exec(`UPDATE subtitles SET status = 'rejected' WHERE id = ?`, id) }
	e.run()
	l := e.subsOf(f)
	if s := one(t, l, "sidecar"); s.Status != "rejected" {
		t.Errorf("sidecar %+v", s)
	}
	if slices.ContainsFunc(l, func(s subs.Subtitle) bool { return s.Kind == "corrected" }) {
		t.Errorf("copy kept: %+v", l)
	}
	if entries, _ := os.ReadDir(e.w.subtitleDir(f)); len(entries) != 0 {
		t.Errorf("copy file kept: %v", entries)
	}
}

// A file in Yomi's own folder is Yomi's whatever happened to it (a backup
// restore, a touch): its fingerprint is refreshed, it is not demoted.
func TestOwnFolderFileStaysYomis(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	os.Chmod(e.media, 0o555)
	t.Cleanup(func() { os.Chmod(e.media, 0o755) })
	e.run()
	d := one(t, e.subsOf(f), "download")
	overwrite(t, d.Path, srt("SYNC", 30))
	if err := e.w.verifyOwn(e.ctx); err != nil {
		t.Fatal(err)
	}
	n := one(t, e.subsOf(f), "download")
	if n.ID != d.ID || !n.WrittenByYomi || n.Status != "in_sync" {
		t.Fatalf("record %+v", n)
	}
	if err := e.w.Reject(e.ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Error("Yomi's own file kept after a reject")
	}
}

// Reject needs no active provider: the status changes and Yomi's file goes,
// nothing is queued.
func TestRejectWithoutProvider(t *testing.T) {
	e := newEnv(t)
	_, _, d := e.downloaded("Dune")
	e.exec(`UPDATE settings SET value = '[{"id":"opensubtitles","enabled":false}]' WHERE key = 'subtitle_providers'`)
	if err := e.w.Reject(e.ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Error("Yomi's file kept")
	}
	if len(e.w.takePendingItems()) != 0 {
		t.Error("queued without a provider")
	}
	if err := e.w.Reject(e.ctx, 99999); !errors.Is(err, subsettings.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

// The remaining quota is shown until OpenSubtitles' reset time has
// passed; then it is unknown again.
func TestRemainingQuotaExpiresAtTheReset(t *testing.T) {
	e := newEnv(t)
	e.w.noteQuota(e.ctx, osProviderID, subprovider.Quota{Remaining: 0, ResetAt: e.now.Add(time.Hour)}, true)
	if st, _ := e.w.Status(e.ctx); st.Remaining == nil || *st.Remaining != 0 {
		t.Fatalf("%+v", st)
	}
	// A login test (no reset time in its answer) keeps the known reset.
	e.client.remaining = 4
	if _, err := e.w.TestProvider(e.ctx, osProviderID, subprovider.Config{"username": "anna", "password": "secret"}); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(2 * time.Hour)
	if st, _ := e.w.Status(e.ctx); st.Remaining != nil || st.DownloadedToday != 1 {
		t.Fatalf("after the reset: %+v", st)
	}
}

// A file host failing after /download counted: the quota records the
// download; a transient failure does not rule the candidate out.
func TestLinkFailureCountsTheQuota(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.linkErr = map[int64]error{1: opensubtitles.ErrUnavailable}
	e.client.files[1] = srt("SYNC", 30)
	st := e.run()
	if st.Stopped != stopUnavailable {
		t.Fatalf("stats %+v", st)
	}
	if q := e.w.quota(e.ctx, osProviderID); q.Downloaded != 1 || q.Remaining == nil || *q.Remaining != 19 {
		t.Fatalf("quota %+v", q)
	}
	if j := e.job(f, "nl"); j != nil && slices.Contains(j.rejected, "opensubtitles:1") {
		t.Fatalf("a transient failure rejected the candidate: %+v", j)
	}
	e.client.linkErr = nil
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.ProviderRef != "1" {
		t.Errorf("stored %+v", d)
	}
}

// A download the check cannot judge (too few cues, an alignment error) is
// kept as unchecked, not ruled out; a later candidate that aligns wins.
func TestUnjudgedDownloadIsAFallback(t *testing.T) {
	e := newEnv(t)
	_, fA, _ := e.movie("A", 1, probeRef, 2)
	_, fB, _ := e.movie("B", 2, probeRef, 1)
	e.client.byHash["h:A.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.files[1] = srt("SPARSE", 30)
	e.client.files[2] = srt("SYNC", 30)
	e.client.byHash["h:B.mkv"] = []opensubtitles.Candidate{cand(3, "nl"), cand(4, "nl")}
	e.client.files[3] = srt("SPARSE", 30)
	e.client.files[4] = srt("WRONG", 30)
	st := e.run()
	if st.Found != 2 {
		t.Fatalf("stats %+v", st)
	}
	if d := one(t, e.subsOf(fA), "download"); d.ProviderRef != "2" || d.Status != "in_sync" {
		t.Errorf("A stored %+v", d)
	}
	if j := e.job(fA, "nl"); slices.Contains(j.rejected, "opensubtitles:1") {
		t.Errorf("A job %+v", j)
	}
	if d := one(t, e.subsOf(fB), "download"); d.ProviderRef != "3" || d.Status != "unchecked" || d.Score != nil {
		t.Errorf("B stored %+v", d)
	}
	if j := e.job(fB, "nl"); slices.Contains(j.rejected, "opensubtitles:3") || !slices.Contains(j.rejected, "opensubtitles:4") || j.result != "found" {
		t.Errorf("B job %+v", j)
	}
}

// An unjudged download is kept when the run stops before a better one.
func TestFallbackKeptWhenTheRunStops(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("A", 1, probeRef, 1)
	e.client.byHash["h:A.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.files[1] = srt("SPARSE", 30)
	e.client.linkErr = map[int64]error{2: opensubtitles.ErrUnavailable}
	if st := e.run(); st.Stopped != stopUnavailable {
		t.Fatalf("stats %+v", st)
	}
	if d := one(t, e.subsOf(f), "download"); d.ProviderRef != "1" || d.Status != "unchecked" {
		t.Errorf("stored %+v", d)
	}
}

// A big first run checks the sidecars of each title in turn, so what the
// admin asks for meanwhile is served before the remaining titles.
func TestAskedForItemServedBeforeTheRemainingSidecarChecks(t *testing.T) {
	e := newEnv(t)
	var asked int64
	for i, name := range []string{"A", "B", "C"} {
		item, f, p := e.movie(name, int64(i+1), probeRef, int64(10-i))
		data := []byte(strings.ReplaceAll(string(srt("SYNC", 30)), "line", name))
		e.sidecar(f, filepath.Join(filepath.Dir(p), name+".nl.srt"), "nl", false, data)
		asked = item
	}
	e.syncer.onSync = func() { e.w.queue([]int64{asked}) } // while A is checked
	e.run()
	var order []string
	for _, s := range e.syncer.texts {
		order = append(order, strings.Fields(s)[1])
	}
	if want := []string{"A", "C", "B"}; !reflect.DeepEqual(order, want) {
		t.Errorf("checked %v, want %v", order, want)
	}
}

// The reference is only extracted when there is something to align.
func TestNoReferenceExtractionWithoutCandidates(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	st := e.run()
	if e.extracts != 0 || st.NotFound != 1 {
		t.Fatalf("extracts %d stats %+v", e.extracts, st)
	}
	if j := e.job(f, "nl"); j.result != "not_found" {
		t.Errorf("job %+v", j)
	}
}

// A reference that fails after a download: the download is kept unchecked
// and checked once the reference can be read.
func TestReferenceFailureAfterADownload(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.extErr = errors.New("ffmpeg failed")
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.Status != "unchecked" || d.CheckedMtime != 0 {
		t.Fatalf("stored %+v", d)
	}
	if j := e.job(f, "nl"); j.result != "reference_failed" || j.nextTry != e.now.Add(retryLater).Unix() {
		t.Fatalf("job %+v", j)
	}
	e.extErr = nil
	e.now = e.now.Add(25 * time.Hour)
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.Status != "in_sync" || d.CheckedMtime == 0 {
		t.Errorf("after the back-off %+v", d)
	}
	if n := len(e.client.downloaded()); n != 1 {
		t.Errorf("downloaded %d times", n)
	}
}

// replaceVideo does what the scanner does when the video at the same path
// changes.
func (e *env) replaceVideo(fileID int64) {
	e.t.Helper()
	tx, err := e.db.Begin()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := subs.VideoReplaced(e.ctx, tx, fileID); err != nil {
		e.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		e.t.Fatal(err)
	}
}

// After the video is replaced, a download is aligned again against the
// new reference, without using the quota.
func TestDownloadRecheckedAfterTheVideoChanged(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	extracts := e.extracts
	e.replaceVideo(f)
	e.w.cfg.Extract = func(ctx context.Context, fileID int64, path string, index int) ([]byte, error) {
		e.extracts++
		return []byte("WEBVTT\n\n" + strings.ReplaceAll(string(srt("REF", 30)), ",", ".")), nil
	}
	st := e.run()
	if st.Checked != 1 || e.extracts != extracts+1 || len(e.client.downloaded()) != 1 {
		t.Fatalf("stats %+v extracts %d downloads %v", st, e.extracts, e.client.downloaded())
	}
	if n := one(t, e.subsOf(f), "download"); n.ID != d.ID || n.Status != "in_sync" || n.CheckedMtime == 0 {
		t.Errorf("record %+v", n)
	}
	// Checked once.
	calls := e.syncer.calls
	e.run()
	if e.syncer.calls != calls {
		t.Error("checked again")
	}
}

// A download that does not fit the new video is ruled out and the next
// candidate is fetched in the same run; one that now needs a correction is
// rewritten corrected.
func TestDownloadThatNoLongerFitsIsReplaced(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	osID := "opensubtitles:" + d.ProviderRef
	e.client.byHash["h:Dune.mkv"] = append(e.client.byHash["h:Dune.mkv"], cand(500, "nl"))
	e.client.files[500] = srt("SHIFT", 30)
	e.replaceVideo(f)
	e.syncer.override = func(sub []cue) (outcome, bool) {
		if strings.HasPrefix(sub[0].Text, "SYNC") {
			return outcome{kind: noMatch, score: 0.1}, true
		}
		return outcome{}, false
	}
	st := e.run()
	if st.Found != 1 || st.OutOfSync != 1 {
		t.Fatalf("stats %+v", st)
	}
	n := one(t, e.subsOf(f), "download")
	if n.ProviderRef != "500" || n.Status != "in_sync" || n.Path != d.Path {
		t.Errorf("record %+v", n)
	}
	if j := e.job(f, "nl"); !slices.Contains(j.rejected, osID) {
		t.Errorf("job %+v", j)
	}

	// Replaced again; now it needs a correction: rewritten in place.
	e.replaceVideo(f)
	e.syncer.override = nil
	e.run()
	c := one(t, e.subsOf(f), "download")
	b, _ := os.ReadFile(c.Path)
	if c.ProviderRef != "500" || c.Status != "in_sync" || !strings.Contains(string(b), "00:00:02,000 --> 00:00:02,500") {
		t.Errorf("record %+v file %q", c, b)
	}
	if n := e.orphans(); n != 0 {
		t.Errorf("%d orphans", n)
	}
}

// A run stops when its time budget is used up; the next run continues.
func TestRunTimeBudget(t *testing.T) {
	e := newEnv(t)
	e.w.cfg.RunBudget = time.Minute
	e.movie("A", 1, probeRef, 2)
	e.movie("B", 2, probeRef, 1)
	e.client.onSearch = func() { e.now = e.now.Add(2 * time.Minute) }
	st := e.run()
	if st.Stopped != stopTime || len(e.client.searched()) != 2 { // hash and TMDB of A
		t.Fatalf("stats %+v searches %+v", st, e.client.searched())
	}
	e.run()
	if s := e.client.searched(); len(s) != 4 || s[2].hash != "h:B.mkv" {
		t.Errorf("searches %+v", s)
	}
}

// A run time missed while Yomi was down is caught up once at start.
func TestMissedRunIsCaughtUp(t *testing.T) {
	e := newEnv(t) // run times 03:00 and 15:00 (UTC)
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.UTC) }
	e.now = at(6, 16, 0)
	if e.w.missedRun(e.ctx) {
		t.Error("caught up without a previous run")
	}
	e.now = at(6, 15, 30)
	e.run() // a full run records its time
	e.now = at(7, 2, 0)
	if e.w.missedRun(e.ctx) {
		t.Error("nothing was missed")
	}
	e.now = at(7, 16, 0) // 03:00 and 15:00 on the 7th were missed: one run
	if !e.w.missedRun(e.ctx) {
		t.Error("missed run not caught up")
	}
	e.now = at(20, 16, 0) // down for two weeks: still one run
	if !e.w.missedRun(e.ctx) {
		t.Error("missed run not caught up after a long break")
	}
}

// A Reject while a download of a replaced video is aligned again: it stays
// rejected (no record, no file), also when the check would correct it.
func TestRejectDuringADownloadRecheckWins(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	e.replaceVideo(f)
	e.syncer.override = func(sub []cue) (outcome, bool) {
		out := make([]cue, len(sub))
		for i, c := range sub {
			out[i] = cue{Start: c.Start + time.Second, End: c.End + time.Second, Text: c.Text}
		}
		return outcome{kind: corrected, cues: out, score: 0.8, correction: `{"ratio":1,"offsetMs":1000}`}, true
	}
	e.syncer.onSync = func() {
		if err := e.w.Reject(e.ctx, d.ID); err != nil {
			t.Error(err)
		}
	}
	e.client.byHash["h:Dune.mkv"] = nil // nothing else to fetch
	e.run()
	if l := e.subsOf(f); slices.ContainsFunc(l, func(s subs.Subtitle) bool { return s.Kind == "download" }) {
		t.Errorf("rejected download back: %+v", l)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Error("rejected download's file is there")
	}
}

// A corrected re-check rewrites the download in place: same record.
func TestDownloadRecheckCorrectsInPlace(t *testing.T) {
	e := newEnv(t)
	_, f, d := e.downloaded("Dune")
	e.replaceVideo(f)
	e.syncer.override = func(sub []cue) (outcome, bool) {
		out := make([]cue, len(sub))
		for i, c := range sub {
			out[i] = cue{Start: c.Start + time.Second, End: c.End + time.Second, Text: c.Text}
		}
		return outcome{kind: corrected, cues: out, score: 0.8, correction: `{"ratio":1,"offsetMs":1000}`}, true
	}
	e.run()
	n := one(t, e.subsOf(f), "download")
	b, _ := os.ReadFile(n.Path)
	if n.ID != d.ID || n.Status != "in_sync" || n.CheckedMtime == 0 || !strings.Contains(string(b), "00:00:01,000 --> 00:00:01,500") {
		t.Errorf("record %+v file %q", n, b)
	}
	if l, _ := e.w.ownedBy(e.ctx, `id = ?`, n.ID); len(l) != 1 || !ours(l[0].path, l[0].fp) {
		t.Error("fingerprint not refreshed")
	}
}

// Shutdown while the reference is read right after a paid download: the
// download is kept, unchecked.
func TestShutdownDuringTheReferenceKeepsTheDownload(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	e.w.cfg.Extract = func(ctx context.Context, fileID int64, path string, index int) ([]byte, error) {
		cancel()
		return nil, ctx.Err()
	}
	e.w.runAndRecord(ctx, nil)
	if d := one(t, e.subsOf(f), "download"); d.Status != "unchecked" || d.CheckedMtime != 0 {
		t.Errorf("stored %+v", d)
	}
}

// A login test (no reset time) right after a start does not keep its count
// forever: it expires at the next UTC midnight.
func TestTestQuotaWithoutResetExpires(t *testing.T) {
	e := newEnv(t)
	if _, err := e.w.TestProvider(e.ctx, osProviderID, subprovider.Config{"username": "anna", "password": "secret"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.w.Status(e.ctx); st.Remaining == nil {
		t.Fatal("no remaining")
	}
	e.now = e.now.Add(24 * time.Hour)
	if st, _ := e.w.Status(e.ctx); st.Remaining != nil {
		t.Errorf("remaining kept: %v", *st.Remaining)
	}
}

func (e *env) storedReason(id int64) string {
	e.t.Helper()
	var r string
	if err := e.db.QueryRow(`SELECT stored_reason FROM subtitles WHERE id = ?`, id).Scan(&r); err != nil {
		e.t.Fatal(err)
	}
	return r
}

// Why a download went to the data folder is recorded.
func TestStoredReason(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("WRONG", 30))
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	e.run()
	if r := e.storedReason(one(t, e.subsOf(f), "download").ID); r != "name_taken" {
		t.Errorf("reason %q", r)
	}
	_, _, d := e.downloaded("Arrival")
	if r := e.storedReason(d.ID); r != "" {
		t.Errorf("next to the video: reason %q", r)
	}
	if os.Geteuid() == 0 {
		return
	}
	_, f3, _ := e.movie("Heat", 3, probeRef, 1)
	e.client.byHash["h:Heat.mkv"] = []opensubtitles.Candidate{cand(13, "nl")}
	e.client.files[13] = srt("SYNC", 30)
	os.Chmod(e.media, 0o555)
	t.Cleanup(func() { os.Chmod(e.media, 0o755) })
	e.run()
	if r := e.storedReason(one(t, e.subsOf(f3), "download").ID); r != "not_writable" {
		t.Errorf("reason %q", r)
	}
}

// --- providers ---

func fcand(ref string) subprovider.Candidate { return subprovider.Candidate{Ref: ref, Language: "nl"} }

// twoProviders gives the worker the fakes a and b, in that order.
func (e *env) twoProviders() (a, b *fakeProvider) {
	calls := &callLog{}
	a, b = newFakeProvider("a"), newFakeProvider("b")
	a.calls, b.calls = calls, calls
	e.useProviders(a, b)
	return a, b
}

func TestRunFallsThroughToNextProvider(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 7, probeRef, 1)
	a, b := e.twoProviders()
	b.cands["nl"] = []subprovider.Candidate{fcand("x1")}
	b.files["x1"] = srt("SYNC", 30)
	if st := e.run(); st.Found != 1 {
		t.Fatalf("stats %+v", st)
	}
	if d := one(t, e.subsOf(f), "download"); d.Provider != "b" || d.ProviderRef != "x1" {
		t.Errorf("stored %+v", d)
	}
	if want := []string{"a search", "b search"}; !reflect.DeepEqual(a.calls.list(), want) {
		t.Errorf("calls %v, want %v", a.calls.list(), want)
	}
	q := a.searched()[0]
	if q.Language != "nl" || q.Kind != "movie" || q.TMDBID != 7 || q.Hash != "h:Dune.mkv" || q.Title != "Dune" || !strings.HasSuffix(q.Path, "Dune.mkv") {
		t.Errorf("query %+v", q)
	}
}

func TestRunFirstProviderWins(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	a, b := e.twoProviders()
	a.cands["nl"] = []subprovider.Candidate{fcand("a1")}
	a.files["a1"] = srt("SYNC", 30)
	b.cands["nl"] = []subprovider.Candidate{fcand("b1")}
	b.files["b1"] = srt("SYNC", 30)
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.Provider != "a" || d.ProviderRef != "a1" {
		t.Errorf("stored %+v", d)
	}
	if len(b.searched()) != 0 || len(b.downloaded()) != 0 {
		t.Errorf("b asked: %v %v", b.searched(), b.downloaded())
	}
}

func TestRunProviderUnauthorizedSkipsItForTheRun(t *testing.T) {
	e := newEnv(t)
	_, fA, _ := e.movie("A", 1, probeRef, 2)
	_, fB, _ := e.movie("B", 2, probeRef, 1)
	a, b := e.twoProviders()
	a.searchErrs = []error{subprovider.ErrUnauthorized}
	b.cands["nl"] = []subprovider.Candidate{fcand("x1")}
	b.files["x1"] = srt("SYNC", 30)
	st := e.run()
	if st.Found != 2 || st.Stopped != "" || len(a.searched()) != 1 {
		t.Fatalf("stats %+v, a searched %d", st, len(a.searched()))
	}
	one(t, e.subsOf(fA), "download")
	one(t, e.subsOf(fB), "download")
	evs, _ := e.events.List(e.ctx, 1)
	if len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
	if _, ok := evs[0].Data["stopped"]; ok {
		t.Errorf("stopped in %+v", evs[0].Data)
	}
	if got, _ := json.Marshal(evs[0].Data["skipped"]); string(got) != `[{"name":"a","provider":"a","reason":"unauthorized"}]` {
		t.Errorf("skipped %s", got)
	}
}

func TestRunSkippedProviderNoBackOff(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.exec(`INSERT INTO subtitle_jobs(file_id, language, tries) VALUES(?, 'nl', 2)`, f)
	a, b := e.twoProviders()
	a.searchErrs = []error{subprovider.ErrQuota}
	if st := e.run(); st.NotFound != 0 {
		t.Errorf("stats %+v", st)
	}
	if j := e.job(f, "nl"); j.nextTry != 0 || j.tries != 2 || j.result != "waiting_for_quota" {
		t.Errorf("job %+v", j)
	}
	if len(b.searched()) != 1 {
		t.Errorf("b searched %d times", len(b.searched()))
	}
	if evs, _ := e.events.List(e.ctx, 1); len(evs) != 1 || evs[0].Data["skipped"] == nil {
		t.Errorf("a run that only skipped a provider is not reported: %+v", evs)
	}
}

// A search error is not "nothing found": tried again in a day, the tries
// unchanged.
func TestRunSearchErrorRetriesLater(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.exec(`INSERT INTO subtitle_jobs(file_id, language, tries) VALUES(?, 'nl', 2)`, f)
	a, b := e.twoProviders()
	a.searchErrs = []error{errors.New("boom")}
	if st := e.run(); st.NotFound != 0 || st.Stopped != "" || len(st.Skipped) != 0 {
		t.Errorf("stats %+v", st)
	}
	if len(b.searched()) != 1 {
		t.Errorf("b searched %d times", len(b.searched()))
	}
	if j := e.job(f, "nl"); j.nextTry != e.now.Add(retryLater).Unix() || j.tries != 2 || j.result != "waiting_for_provider" {
		t.Errorf("job %+v", j)
	}
}

// A provider skipped for its login or an outage says so in the job; no
// back-off, the tries unchanged.
func TestRunSkippedProviderJobResult(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{subprovider.ErrUnauthorized, "waiting_for_login"},
		{subprovider.ErrNotConfigured, "waiting_for_login"},
		{subprovider.ErrUnavailable, "waiting_for_provider"},
	} {
		e := newEnv(t)
		_, f, _ := e.movie("Dune", 1, probeRef, 1)
		e.exec(`INSERT INTO subtitle_jobs(file_id, language, tries, last_result) VALUES(?, 'nl', 2, 'no_match')`, f)
		a, _ := e.twoProviders()
		a.searchErrs = []error{c.err}
		e.run()
		if j := e.job(f, "nl"); j.nextTry != 0 || j.tries != 2 || j.result != c.want {
			t.Errorf("%v: job %+v", c.err, j)
		}
	}
}

func TestRunUncountedStopKeepsDownloadSlot(t *testing.T) {
	e := newEnv(t)
	e.movie("Dune", 1, probeRef, 1)
	a, b := e.twoProviders()
	a.cands["nl"] = []subprovider.Candidate{fcand("a1")}
	a.downErrs = map[string]error{"a1": subprovider.ErrUnauthorized}
	for i := range maxDownloads {
		ref := "b" + strconv.Itoa(i)
		b.cands["nl"] = append(b.cands["nl"], fcand(ref))
		b.files[ref] = srt("WRONG", 30)
	}
	e.run()
	if len(b.downloaded()) != maxDownloads {
		t.Errorf("b downloaded %v, want %d tries", b.downloaded(), maxDownloads)
	}
}

func TestRunQuotaRunsOutMidLoopFallsThrough(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	osp := e.w.cfg.Providers[0]
	b := newFakeProvider("b")
	e.useProviders(osp, b)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(1, "nl"), cand(2, "nl")}
	e.client.files[1] = srt("WRONG", 30)
	e.client.files[2] = srt("SYNC", 30)
	e.client.remaining = 1
	b.cands["nl"] = []subprovider.Candidate{fcand("x1")}
	b.files["x1"] = srt("SYNC", 30)
	if st := e.run(); st.Found != 1 {
		t.Fatalf("stats %+v", st)
	}
	if d := one(t, e.subsOf(f), "download"); d.Provider != "b" {
		t.Errorf("stored %+v", d)
	}
	if got := e.client.downloaded(); len(got) != 1 {
		t.Errorf("opensubtitles downloads %v", got)
	}
}

func TestRunAllProvidersNothingBacksOff(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	e.twoProviders()
	if st := e.run(); st.NotFound != 1 {
		t.Errorf("stats %+v", st)
	}
	if j := e.job(f, "nl"); j.nextTry != e.now.Add(backOff).Unix() || j.tries != 1 || j.result != "not_found" {
		t.Errorf("job %+v", j)
	}
}

func TestRunStopsWhenNoProviderLeft(t *testing.T) {
	e := newEnv(t)
	e.movie("A", 1, probeRef, 2)
	e.movie("B", 2, probeRef, 1)
	a, b := e.twoProviders()
	a.searchErrs = []error{subprovider.ErrUnavailable}
	b.searchErrs = []error{subprovider.ErrUnavailable}
	st := e.run()
	want := []Skip{{"a", "a", stopUnavailable}, {"b", "b", stopUnavailable}}
	if st.Stopped != stopUnavailable || !reflect.DeepEqual(st.Skipped, want) {
		t.Fatalf("stats %+v", st)
	}
	if len(a.searched()) != 1 || len(b.searched()) != 1 {
		t.Errorf("searched %d %d", len(a.searched()), len(b.searched()))
	}
}

func TestRunMaxDownloadsAcrossProviders(t *testing.T) {
	e := newEnv(t)
	e.movie("Dune", 1, probeRef, 1)
	a, b := e.twoProviders()
	for i := range maxDownloads + 1 {
		ref := "a" + strconv.Itoa(i)
		a.cands["nl"] = append(a.cands["nl"], fcand(ref))
		a.files[ref] = srt("WRONG", 30)
	}
	b.cands["nl"] = []subprovider.Candidate{fcand("b1")}
	b.files["b1"] = srt("SYNC", 30)
	e.run()
	if len(a.downloaded()) != maxDownloads || len(b.searched()) != 0 {
		t.Errorf("a downloaded %v, b searched %v", a.downloaded(), b.searched())
	}
}

func TestRunOffWithoutActiveProvider(t *testing.T) {
	e := newEnv(t)
	e.exec(`UPDATE settings SET value = '[{"id":"opensubtitles","enabled":false}]' WHERE key = 'subtitle_providers'`)
	if _, err := e.w.run(e.ctx, nil); !errors.Is(err, subsettings.ErrOff) {
		t.Errorf("run: %v", err)
	}
	if st, err := e.w.Status(e.ctx); st.Enabled || err != nil {
		t.Errorf("status %+v %v", st, err)
	}
}

func TestRejectStoresProviderRef(t *testing.T) {
	e := newEnv(t)
	_, f, _ := e.movie("Dune", 1, probeRef, 1)
	a, b := e.twoProviders()
	b.cands["nl"] = []subprovider.Candidate{fcand("x9"), fcand("x10")}
	b.files["x9"] = srt("SYNC", 30)
	b.files["x10"] = srt("SYNC", 30)
	e.run()
	d := one(t, e.subsOf(f), "download")
	if err := e.w.Reject(e.ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if j := e.job(f, "nl"); !slices.Contains(j.rejected, "b:x9") {
		t.Fatalf("job %+v", j)
	}
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.ProviderRef != "x10" {
		t.Errorf("stored %+v", d)
	}
	if got := b.downloaded(); !reflect.DeepEqual(got, []string{"x9", "x10"}) {
		t.Errorf("b downloaded %v", got)
	}
	_ = a
}

func TestQuotaPerProvider(t *testing.T) {
	e := newEnv(t)
	_, fA, _ := e.movie("A", 1, probeRef, 2)
	_, fB, _ := e.movie("B", 2, probeRef, 1)
	osp := e.w.cfg.Providers[0]
	b := newFakeProvider("b")
	e.useProviders(osp, b)
	e.client.byHash["h:A.mkv"] = []opensubtitles.Candidate{cand(1, "nl")}
	e.client.files[1] = srt("SYNC", 30)
	e.client.remaining = 6
	b.cands["nl"] = []subprovider.Candidate{fcand("x1")}
	b.files["x1"] = srt("SYNC", 30)
	if st := e.run(); st.Found != 2 {
		t.Fatalf("stats %+v", st)
	}
	if d := one(t, e.subsOf(fA), "download"); d.Provider != "opensubtitles" {
		t.Errorf("A %+v", d)
	}
	if d := one(t, e.subsOf(fB), "download"); d.Provider != "b" {
		t.Errorf("B %+v", d)
	}
	var v string
	if err := e.db.QueryRow(`SELECT value FROM settings WHERE key = 'subtitle_quota.opensubtitles'`).Scan(&v); err != nil || !strings.Contains(v, `"remaining":5`) {
		t.Errorf("opensubtitles quota %q %v", v, err)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'subtitle_quota.b'`).Scan(&n)
	if n != 0 {
		t.Error("quota stored for a provider without one")
	}
	if st, _ := e.w.Status(e.ctx); st.Remaining == nil || *st.Remaining != 5 || st.DownloadedToday != 1 {
		t.Errorf("status %+v", st)
	}
}

// Testing a provider that is not available (no API key in this build) is
// the admin's request error, not the provider's.
func TestTestProviderUnavailable(t *testing.T) {
	e := newEnv(t)
	e.w.cfg.Providers = []subprovider.Provider{opensubtitles.ProviderFor(func() opensubtitles.API { return e.client }, false)}
	_, err := e.w.TestProvider(e.ctx, "opensubtitles", subprovider.Config{"username": "anna", "password": "secret"})
	if !errors.Is(err, subsettings.ErrProviderUnavailable) || errors.As(err, new(*subsettings.UpstreamError)) {
		t.Errorf("err %v", err)
	}
	if len(e.client.logins) != 0 {
		t.Errorf("logged in: %v", e.client.logins)
	}
}

func TestTestProviderUsesGivenConfig(t *testing.T) {
	e := newEnv(t)
	e.client.remaining = 9
	rem, err := e.w.TestProvider(e.ctx, "opensubtitles", subprovider.Config{"username": "u", "password": "new"})
	if err != nil || rem == nil || *rem != 9 {
		t.Fatalf("%v %v", rem, err)
	}
	if !reflect.DeepEqual(e.client.logins, []string{"u"}) || !reflect.DeepEqual(e.client.passwords, []string{"new"}) {
		t.Errorf("logins %v %v", e.client.logins, e.client.passwords)
	}
	// Other values than the stored ones: their quota is not the stored login's.
	if q := e.w.quota(e.ctx, osProviderID); q.Remaining != nil {
		t.Errorf("quota of other values recorded: %+v", q)
	}
	e.client.remaining = 8
	if _, err := e.w.TestProvider(e.ctx, "opensubtitles", subprovider.Config{"username": "anna", "password": "secret"}); err != nil {
		t.Fatal(err)
	}
	if q := e.w.quota(e.ctx, osProviderID); q.Remaining == nil || *q.Remaining != 8 {
		t.Errorf("quota %+v", q)
	}
	if _, err := e.w.TestProvider(e.ctx, "nope", nil); !errors.Is(err, subsettings.ErrUnknownProvider) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := e.w.TestProvider(e.ctx, "opensubtitles", subprovider.Config{"username": "u"}); !errors.Is(err, subprovider.ErrNotConfigured) {
		t.Errorf("not configured: %v", err)
	}
	e.client.loginErr = opensubtitles.ErrUnauthorized
	var up *subsettings.UpstreamError
	_, err = e.w.TestProvider(e.ctx, "opensubtitles", subprovider.Config{"username": "u", "password": "other"})
	if !errors.As(err, &up) || !errors.Is(err, subprovider.ErrUnauthorized) {
		t.Errorf("refused: %v", err)
	}
}

// OpenSubtitles works without an account: no login, the download is kept.
func TestRunWithoutAccount(t *testing.T) {
	e := newEnv(t)
	e.exec(`DELETE FROM settings WHERE key IN ('opensubtitles_username', 'opensubtitles_password')`)
	_, f, _ := e.movie("Dune", 438631, probeRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	if st := e.run(); st.Found != 1 {
		t.Fatalf("stats %+v", st)
	}
	e.client.mu.Lock()
	logins := len(e.client.logins)
	e.client.mu.Unlock()
	if logins != 0 {
		t.Errorf("logged in %d times without an account", logins)
	}
	one(t, e.subsOf(f), "download")
}

// A check that cannot judge a subtitle records why (check_note), and a
// later verdict clears it: no embedded text subtitle to compare with, or
// too few cues.
func TestUncheckedSidecarRecordsWhy(t *testing.T) {
	e := newEnv(t)
	_, fNoRef, _ := e.movie("NoRef", 1, probeNoRef, 100)
	e.sidecar(fNoRef, filepath.Join(e.media, "NoRef.nl.srt"), "nl", false, srt("SYNC", 300))
	_, fSparse, _ := e.movie("Sparse", 2, probeRef, 200)
	e.sidecar(fSparse, filepath.Join(e.media, "Sparse.nl.srt"), "nl", false, srt("SPARSE", 300))
	_, fOK, _ := e.movie("OK", 3, probeRef, 300)
	e.sidecar(fOK, filepath.Join(e.media, "OK.nl.srt"), "nl", false, srt("SYNC", 300))
	e.run()
	note := func(fileID int64) (status, note string) {
		t.Helper()
		if err := e.db.QueryRow(`SELECT status, check_note FROM subtitles WHERE file_id = ?`, fileID).Scan(&status, &note); err != nil {
			t.Fatal(err)
		}
		return
	}
	if s, n := note(fNoRef); s != "unchecked" || n != "no_reference" {
		t.Errorf("no reference: %s %q", s, n)
	}
	if s, n := note(fSparse); s != "unchecked" || n == "" {
		t.Errorf("sparse: %s %q", s, n)
	}
	if s, n := note(fOK); s != "in_sync" || n != "" {
		t.Errorf("in sync: %s %q", s, n)
	}
}

// --- audio sync (no reference track) ---

// noteOf is a subtitle's status and check_note.
func (e *env) noteOf(id int64) (status, note string) {
	e.t.Helper()
	if err := e.db.QueryRow(`SELECT status, check_note FROM subtitles WHERE id = ?`, id).Scan(&status, &note); err != nil {
		e.t.Fatal(err)
	}
	return
}

func TestSidecarSyncedToAudio(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SYNC", 30))
	st := e.run()
	s := one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "in_sync" || note != "" {
		t.Errorf("status %s note %q", status, note)
	}
	if !strings.Contains(s.Correction, `"method":"audio"`) {
		t.Errorf("correction %s", s.Correction)
	}
	if st.Checked != 1 || e.speeches != 1 || e.extracts != 0 || e.syncer.calls != 0 {
		t.Errorf("stats %+v speeches %d extracts %d syncs %d", st, e.speeches, e.extracts, e.syncer.calls)
	}
}

// A download for a video without a reference is checked against the audio
// in the run that fetched it: corrected in place.
func TestDownloadCorrectedToAudio(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	_, f, _ := e.movie("Dune", 1, probeNoRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SHIFT", 30)
	e.run()
	d := one(t, e.subsOf(f), "download")
	b, _ := os.ReadFile(d.Path)
	if d.Status != "in_sync" || d.CheckedMtime == 0 || !strings.Contains(d.Correction, `"method":"audio"`) ||
		!strings.Contains(string(b), "00:00:02,000 --> 00:00:02,500") {
		t.Errorf("download %+v file %q", d, b)
	}
	if d.Path != filepath.Join(e.media, "Dune.nl.srt") {
		t.Errorf("stored at %s", d.Path)
	}
	if n := e.orphans(); n != 0 {
		t.Errorf("%d orphans", n)
	}
	// Checked once.
	calls := e.syncer.audioCalls
	e.run()
	if e.syncer.audioCalls != calls || len(e.client.downloaded()) != 1 {
		t.Errorf("checked again (%d) or downloaded again %v", e.syncer.audioCalls-calls, e.client.downloaded())
	}
}

// Audio never rules a subtitle out: an inconclusive download is kept
// unchecked and its candidate is not rejected.
func TestAudioInconclusiveKeepsTheDownload(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	_, f, _ := e.movie("Dune", 1, probeNoRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl"), cand(13, "nl")}
	e.client.files[12] = srt("WRONG", 30)
	e.client.files[13] = srt("SYNC", 30)
	st := e.run()
	d := one(t, e.subsOf(f), "download")
	if status, note := e.noteOf(d.ID); status != "unchecked" || note != reasonAudioInconclusive {
		t.Errorf("status %s note %q", status, note)
	}
	if _, err := os.Stat(d.Path); err != nil || d.ProviderRef != "12" {
		t.Errorf("download %+v: %v", d, err)
	}
	if j := e.job(f, "nl"); len(j.rejected) != 0 || j.result != "found" {
		t.Errorf("job %+v", j)
	}
	if st.OutOfSync != 0 || !reflect.DeepEqual(e.client.downloaded(), []int64{12}) {
		t.Errorf("stats %+v downloads %v", st, e.client.downloaded())
	}
}

func TestAudioSyncOff(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	e.set(subsettings.KeyAudioSync, "off")
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SYNC", 30))
	_, f2, _ := e.movie("Arrival", 2, probeNoRef, 2)
	e.client.byHash["h:Arrival.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SHIFT", 30)
	e.run()
	s := one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "unchecked" || note != "no_reference" {
		t.Errorf("status %s note %q", status, note)
	}
	if d := one(t, e.subsOf(f2), "download"); d.Status != "unchecked" || d.CheckedMtime == 0 {
		t.Errorf("download %+v", d)
	}
	if e.speeches != 0 || e.syncer.audioCalls != 0 {
		t.Errorf("speeches %d, audio syncs %d", e.speeches, e.syncer.audioCalls)
	}
}

func TestAudioFailureBacksOff(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	item, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SYNC", 30))
	e.speechErr = errors.New("ffmpeg failed")
	e.run()
	if e.speeches != 1 {
		t.Fatalf("speeches %d", e.speeches)
	}
	if j := e.job(f, "nl"); j == nil || j.result != "audio_failed" || j.nextTry != e.now.Add(retryLater).Unix() {
		t.Fatalf("job %+v", j)
	}
	if s := one(t, e.subsOf(f), "sidecar"); s.Status != "unchecked" || s.CheckedMtime != 0 {
		t.Fatalf("sidecar %+v", s)
	}
	e.now = e.now.Add(12 * time.Hour)
	e.run()
	if e.speeches != 1 {
		t.Error("tried again during the back-off")
	}
	// Asked for by the admin: the back-off does not apply.
	e.speechErr = nil
	if _, err := e.w.runAndRecord(e.ctx, []int64{item}); err != nil {
		t.Fatal(err)
	}
	if s := one(t, e.subsOf(f), "sidecar"); s.Status != "in_sync" || e.speeches != 2 {
		t.Errorf("scoped run: %+v, speeches %d", s, e.speeches)
	}
}

// A failed audio check right after a download: the download is kept
// unchecked and checked once the speech can be read.
func TestAudioFailureAfterADownload(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	_, f, _ := e.movie("Dune", 1, probeNoRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SYNC", 30)
	e.speechErr = errors.New("ffmpeg failed")
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.Status != "unchecked" || d.CheckedMtime != 0 {
		t.Fatalf("stored %+v", d)
	}
	if j := e.job(f, "nl"); j.result != "audio_failed" || j.nextTry != e.now.Add(retryLater).Unix() {
		t.Fatalf("job %+v", j)
	}
	e.speechErr = nil
	e.now = e.now.Add(25 * time.Hour)
	e.run()
	if d := one(t, e.subsOf(f), "download"); d.Status != "in_sync" || d.CheckedMtime == 0 {
		t.Errorf("after the back-off %+v", d)
	}
	if n := len(e.client.downloaded()); n != 1 {
		t.Errorf("downloaded %d times", n)
	}
}

func TestSpeechExtractedOncePerRun(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	e.set("subtitle_languages", "nl,en")
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	if err := subs.NewStore(e.db).SyncSidecars(e.ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	nl, en := filepath.Join(filepath.Dir(p), "Dune.nl.srt"), filepath.Join(filepath.Dir(p), "Dune.en.srt")
	for _, x := range []string{nl, en} {
		if err := os.WriteFile(x, srt("SYNC", 30), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := subs.NewStore(e.db).SyncSidecars(e.ctx, f, []subs.Sidecar{{Path: nl, Language: "nl"}, {Path: en, Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	e.run()
	if e.speeches != 1 || e.syncer.audioCalls != 2 {
		t.Errorf("speeches %d, audio syncs %d", e.speeches, e.syncer.audioCalls)
	}
}

// A subtitle left unchecked for want of a reference before audio sync (or
// while it was off) is checked against the audio once it is on.
func TestOldNoReferenceRowCheckedAgainstAudio(t *testing.T) {
	e := newEnv(t)
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SYNC", 30))
	e.run() // no speech detection: as before audio sync
	s := one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "unchecked" || note != "no_reference" || s.CheckedMtime == 0 {
		t.Fatalf("before: %s %q %+v", status, note, s)
	}
	e.useSpeech()
	e.run()
	s = one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "in_sync" || note != "" || !strings.Contains(s.Correction, `"method":"audio"`) {
		t.Errorf("after: %s %q %+v", status, note, s)
	}
}

func TestAudioOffThenOn(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	e.set(subsettings.KeyAudioSync, "off")
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SHIFT", 30))
	e.run()
	s := one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "unchecked" || note != "no_reference" || e.speeches != 0 {
		t.Fatalf("off: %s %q speeches %d", status, note, e.speeches)
	}
	e.exec(`DELETE FROM settings WHERE key = ?`, subsettings.KeyAudioSync)
	e.run()
	s = one(t, e.subsOf(f), "sidecar")
	c := one(t, e.subsOf(f), "corrected")
	if s.Status != "corrected" || e.speeches != 1 || !strings.Contains(c.Correction, `"method":"audio"`) {
		t.Errorf("on: sidecar %+v copy %+v speeches %d", s, c, e.speeches)
	}
}

// A download fetched while audio sync is off is noted no_reference, so it is
// checked against the audio once that is switched on.
func TestAudioOffThenOnDownload(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	e.set(subsettings.KeyAudioSync, "off")
	_, f, _ := e.movie("Dune", 1, probeNoRef, 1)
	e.client.byHash["h:Dune.mkv"] = []opensubtitles.Candidate{cand(12, "nl")}
	e.client.files[12] = srt("SHIFT", 30)
	e.run()
	d := one(t, e.subsOf(f), "download")
	if status, note := e.noteOf(d.ID); status != "unchecked" || note != reasonNoReference || e.speeches != 0 {
		t.Fatalf("off: %s %q speeches %d", status, note, e.speeches)
	}
	e.exec(`DELETE FROM settings WHERE key = ?`, subsettings.KeyAudioSync)
	e.run()
	d = one(t, e.subsOf(f), "download")
	if status, note := e.noteOf(d.ID); status != "in_sync" || note != "" || e.speeches != 1 ||
		!strings.Contains(d.Correction, `"method":"audio"`) {
		t.Errorf("on: %+v note %q speeches %d", d, note, e.speeches)
	}
	if len(e.client.downloaded()) != 1 {
		t.Errorf("downloaded again %v", e.client.downloaded())
	}
}

// Too little speech (or no audio) is its own note, not checked again.
func TestNoSpeechNotRetried(t *testing.T) {
	e := newEnv(t)
	calls := 0
	e.w.cfg.Speech = func(ctx context.Context, fileID int64, path string, info probe.Info) ([]subsync.Interval, error) {
		calls++
		return nil, nil // no audio
	}
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, srt("SYNC", 30))
	e.run()
	s := one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "unchecked" || note != "no_speech" {
		t.Fatalf("%s %q", status, note)
	}
	e.run()
	if calls != 1 || e.syncer.audioCalls != 0 {
		t.Errorf("speech %d, audio syncs %d", calls, e.syncer.audioCalls)
	}
}

// A subtitle without readable lines is not worth detecting speech for.
func TestUnreadableSubtitleSkipsSpeech(t *testing.T) {
	e := newEnv(t)
	e.useSpeech()
	_, f, p := e.movie("Dune", 1, probeNoRef, 1)
	e.sidecar(f, filepath.Join(filepath.Dir(p), "Dune.nl.srt"), "nl", false, []byte("not a subtitle\n"))
	e.run()
	s := one(t, e.subsOf(f), "sidecar")
	if status, note := e.noteOf(s.ID); status != "unchecked" || note != reasonSubtitleSparse || e.speeches != 0 {
		t.Errorf("%s %q speeches %d", status, note, e.speeches)
	}
}

// SyncNow checks every sidecar of a movie again, also one checked before
// and one in a language nobody asked for, without a provider and without
// a search; a rejected one stays rejected.
func TestSyncNowChecksAgain(t *testing.T) {
	e := newEnv(t)
	item, f, p := e.movie("Dune", 1, probeRef, 1)
	dir := filepath.Dir(p)
	nl, fr, de := filepath.Join(dir, "Dune.nl.srt"), filepath.Join(dir, "Dune.fr.srt"), filepath.Join(dir, "Dune.de.srt")
	for path, data := range map[string][]byte{nl: srt("SHIFT", 30), fr: srt("SYNC", 30), de: srt("SYNC", 30)} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.w.store.SyncSidecars(e.ctx, f, []subs.Sidecar{{Path: nl, Language: "nl"}, {Path: fr, Language: "fr"}, {Path: de, Language: "de"}}); err != nil {
		t.Fatal(err)
	}
	e.run()
	oldCopy := one(t, e.subsOf(f), "corrected")
	byLang := func() map[string]subs.Subtitle {
		out := map[string]subs.Subtitle{}
		for _, s := range e.subsOf(f) {
			if s.Kind == "sidecar" {
				out[s.Language] = s
			}
		}
		return out
	}
	if s := byLang(); s["nl"].Status != "corrected" || s["fr"].Status != "unchecked" {
		t.Fatalf("after the run: %+v", s)
	}
	e.exec(`UPDATE subtitles SET status = 'rejected' WHERE path = ?`, de)

	// Without a provider; nl is in sync now.
	e.exec(`UPDATE settings SET value = '[{"id":"opensubtitles","enabled":false}]' WHERE key = 'subtitle_providers'`)
	os.WriteFile(nl, srt("SYNC", 30), 0o644)
	searches := len(e.client.searched())
	if err := e.w.SyncNow(e.ctx, item); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.w.Status(e.ctx); st.Queued != 1 {
		t.Errorf("queued %d", st.Queued)
	}
	e.w.drain(e.ctx)
	s := byLang()
	if s["nl"].Status != "in_sync" || s["fr"].Status != "in_sync" || s["de"].Status != "rejected" {
		t.Errorf("after SyncNow: nl %s, fr %s, de %s", s["nl"].Status, s["fr"].Status, s["de"].Status)
	}
	if _, err := os.Stat(oldCopy.Path); !os.IsNotExist(err) {
		t.Error("the old corrected copy is still there")
	}
	if len(e.client.searched()) != searches {
		t.Error("SyncNow searched")
	}
	if st, _ := e.w.Status(e.ctx); st.Queued != 0 || st.Running {
		t.Errorf("status after %+v", st)
	}

	series := e.exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('series', ?, 'S', 's', 1)`, e.lib)
	sid, _ := series.LastInsertId()
	if err := e.w.SyncNow(e.ctx, sid); !errors.Is(err, subsettings.ErrNotPlayable) {
		t.Errorf("series: %v", err)
	}
	if err := e.w.SyncNow(e.ctx, 999999); !errors.Is(err, subsettings.ErrItemNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

// A sync asked for during a full run goes between two titles.
func TestSyncNowServedDuringAFullRun(t *testing.T) {
	e := newEnv(t)
	var last int64
	for i, name := range []string{"A", "B", "C"} {
		item, f, p := e.movie(name, int64(i+1), probeRef, int64(10-i))
		lang := "nl"
		if name == "C" {
			lang = "fr" // not wanted: only a sync checks it
		}
		data := []byte(strings.ReplaceAll(string(srt("SYNC", 30)), "line", name))
		e.sidecar(f, filepath.Join(filepath.Dir(p), name+"."+lang+".srt"), lang, false, data)
		last = item
	}
	asked := false
	e.syncer.onSync = func() {
		if !asked {
			asked = true
			if err := e.w.SyncNow(e.ctx, last); err != nil { // while A is checked
				t.Error(err)
			}
		}
	}
	e.run()
	var order []string
	for _, s := range e.syncer.texts {
		order = append(order, strings.Fields(s)[1])
	}
	if want := []string{"A", "C", "B"}; !reflect.DeepEqual(order, want) {
		t.Errorf("checked %v, want %v", order, want)
	}
}
