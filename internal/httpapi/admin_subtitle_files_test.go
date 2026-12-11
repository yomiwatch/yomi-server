package httpapi

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
)

type subFileResp struct {
	ID         int64           `json:"id"`
	Language   string          `json:"language"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Correction json.RawMessage `json:"correction"`
	Score      *float64        `json:"score"`
	Location   string          `json:"location"`
	Reason     string          `json:"locationReason"`
}

func (e *env) addSubRow(fileID int64, kind, lang, status, corr string) int64 {
	e.t.Helper()
	r, err := e.db.Exec(`INSERT INTO subtitles(file_id, kind, path, language, status, correction, score)
		VALUES(?, ?, ?, ?, ?, ?, 0.97)`, fileID, kind, "/s/"+itoa(fileID)+kind+lang+status+".srt", lang, status, corr)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

// subsOn switches on an available provider: without an active one the
// subtitle work is skipped.
func (e *env) subsOn() {
	e.t.Helper()
	e.api.cfg.SubtitleProviders = []subprovider.Provider{fakeProvider{id: "a", available: true}}
	wantStatus(e.t, e.adminDo("POST", "/providers/a", nil), 200) // added and switched on
	wantStatus(e.t, e.adminDo("PUT", "/providers/a", map[string]any{
		"fields": map[string]string{"username": "u", "password": "p"},
	}), 200)
}

func TestBrowseSubtitlesOffDoesNothing(t *testing.T) {
	e := newEnv(t) // the default language "en" must not switch it on
	e.movie("Plain", probeH264, "")
	r := e.browse("kind=movie")
	if len(r.Items[0].SubtitleStatus) != 0 || r.Counts.NoSubs != 0 {
		t.Fatalf("subtitles off: %+v %+v", r.Items[0].SubtitleStatus, r.Counts)
	}
	if r := e.browse("kind=movie&filter=nosubs"); r.Total != 0 {
		t.Fatalf("total = %d", r.Total)
	}
}

func TestBrowseSubtitleStatusFilterAndCounts(t *testing.T) {
	e := newEnv(t) // wanted language defaults to "en"
	e.subsOn()
	emb, _ := e.movie("Embedded", probeWithSubs(t, "eng"), "")
	synced, sf := e.movie("Synced", probeH264, "")
	pend, pf := e.movie("Pending", probeH264, "")
	none, nf := e.movie("Nothing", probeH264, "")
	bad, bf := e.movie("Bad", probeH264, "")
	e.addSubRow(sf, "download", "en", "in_sync", `{"offsetMs":2400}`)
	e.addSubRow(pf, "sidecar", "en", "unchecked", "")
	e.addSubRow(nf, "sidecar", "nl", "in_sync", "") // other language
	e.addSubRow(bf, "sidecar", "en", "out_of_sync", "")
	e.addSubRow(bf, "download", "en", "rejected", "")
	_ = nf
	r := e.browse("kind=movie")
	want := map[int64]string{emb: "ok", synced: "ok", pend: "pending", none: "none", bad: "none"}
	for _, it := range r.Items {
		if raw := it.SubtitleStatus; raw["en"] != want[it.ID] {
			t.Errorf("item %d status = %v, want %s", it.ID, raw, want[it.ID])
		}
	}
	if r.Counts.NoSubs != 2 {
		t.Fatalf("noSubs = %d, want 2", r.Counts.NoSubs)
	}
	f := e.browse("kind=movie&filter=nosubs")
	if f.Total != 2 || len(f.Items) != 2 || f.Counts.All != 5 {
		t.Fatalf("filter = %d items, total %d, counts %+v", len(f.Items), f.Total, f.Counts)
	}
	for _, it := range f.Items {
		if it.ID != none && it.ID != bad {
			t.Fatalf("unexpected item %d in nosubs", it.ID)
		}
	}
	// Nothing wanted: no chips, nothing missing.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"subtitleLanguages": []string{}}), 200)
	if r := e.browse("kind=movie&filter=nosubs"); r.Total != 0 || r.Counts.NoSubs != 0 {
		t.Fatalf("no languages: %+v", r.Counts)
	}
}

func TestDetailSubtitleFiles(t *testing.T) {
	e := newEnv(t)
	e.subsOn()
	id, fid := e.movie("Film", probeH264, "")
	orig := e.addSubRow(fid, "sidecar", "en", "corrected", `{"ratio":1.042709,"offsetMs":0}`)
	cp := e.addSubRow(fid, "corrected", "en", "in_sync", `{"ratio":1.042709,"offsetMs":0}`)
	e.mustExec(`UPDATE subtitles SET origin_id = ? WHERE id = ?`, orig, cp)
	e.mustExec(`INSERT INTO subtitle_jobs(file_id, language, last_result, next_try) VALUES(?, 'nl', 'not_found', 99)`, fid)
	w := e.adminDo("GET", "/items/"+itoa(id), nil)
	wantStatus(t, w, 200)
	d := decodeBody[struct {
		SubtitleLanguages []string          `json:"subtitleLanguages"`
		SubtitleStatus    map[string]string `json:"subtitleStatus"`
		Files             []struct {
			SubtitleFiles []subFileResp `json:"subtitleFiles"`
			SubtitleJobs  []struct {
				Language   string `json:"language"`
				LastResult string `json:"lastResult"`
				NextTry    int64  `json:"nextTry"`
			} `json:"subtitleJobs"`
		} `json:"files"`
	}](t, w)
	f := d.Files[0]
	if len(f.SubtitleFiles) != 2 || f.SubtitleFiles[1].Kind != "corrected" || f.SubtitleFiles[1].Status != "in_sync" ||
		f.SubtitleFiles[0].Status != "corrected" || string(f.SubtitleFiles[1].Correction) == "null" || f.SubtitleFiles[1].Score == nil {
		t.Fatalf("subtitleFiles = %+v", f.SubtitleFiles)
	}
	if len(f.SubtitleJobs) != 1 || f.SubtitleJobs[0].LastResult != "not_found" || f.SubtitleJobs[0].NextTry != 99 {
		t.Fatalf("jobs = %+v", f.SubtitleJobs)
	}
	if d.SubtitleStatus["en"] != "ok" || len(d.SubtitleLanguages) != 1 {
		t.Fatalf("status = %v %v", d.SubtitleStatus, d.SubtitleLanguages)
	}
}

func TestSeriesSubtitleStatusAndEpisodes(t *testing.T) {
	e := newEnv(t)
	e.subsOn()
	s, s1, _ := e.series("Show")
	e.mustExec(`DELETE FROM items WHERE kind = 'episode'`)
	_, f1 := e.addEpisode(s1, 1, 1, "E1", probeH264, "")
	e2, f2 := e.addEpisode(s1, 1, 2, "E2", probeH264, "")
	e.addSubRow(f1, "download", "en", "in_sync", "")
	r := e.browse("kind=series")
	if c := r.Items[0].SubtitleCoverage["en"]; r.Items[0].SubtitleStatus["en"] != "partial" || c.OK != 1 || c.Total != 2 || c.Pending != 0 || r.Counts.NoSubs != 1 {
		t.Fatalf("series = %v %+v, counts %+v", r.Items[0].SubtitleStatus, c, r.Counts)
	}
	e.addSubRow(f2, "sidecar", "en", "unchecked", "")
	if r := e.browse("kind=series"); r.Items[0].SubtitleStatus["en"] != "pending" || r.Items[0].SubtitleCoverage["en"].Pending != 1 || r.Counts.NoSubs != 0 {
		t.Fatalf("pending series = %v %+v", r.Items[0].SubtitleStatus, r.Counts)
	}
	e.mustExec(`UPDATE subtitles SET status = 'rejected' WHERE file_id = ? AND kind = 'sidecar'`, f2)
	e.addSubRow(f2, "download", "en", "in_sync", "")
	if r := e.browse("kind=series"); r.Items[0].SubtitleStatus["en"] != "ok" || r.Counts.NoSubs != 0 {
		t.Fatalf("series = %v", r.Items[0].SubtitleStatus)
	}
	if r := e.browse("kind=series&filter=nosubs"); r.Total != 0 {
		t.Fatalf("nosubs total = %d", r.Total)
	}
	w := e.adminDo("GET", "/items/"+itoa(s), nil)
	var d struct {
		Seasons []struct {
			Episodes []struct {
				ID             int64             `json:"id"`
				SubtitleStatus map[string]string `json:"subtitleStatus"`
				Files          []struct {
					SubtitleFiles []subFileResp `json:"subtitleFiles"`
				} `json:"files"`
			} `json:"episodes"`
		} `json:"seasons"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	for _, ep := range d.Seasons[0].Episodes {
		if ep.SubtitleStatus["en"] != "ok" || len(ep.Files[0].SubtitleFiles) == 0 {
			t.Fatalf("episode %d = %+v (e2=%d)", ep.ID, ep, e2)
		}
	}
}

// Status is read for the items of the page only, and the filter and counts
// run in SQL over everything.
func TestBrowseSubtitlesBeyondOnePage(t *testing.T) {
	e := newEnv(t)
	e.subsOn()
	var ids, files []int64
	for i := 0; i < 130; i++ {
		id, f := e.movie("Movie "+itoa(int64(1000+i)), probeH264, "")
		ids, files = append(ids, id), append(files, f)
	}
	for i := 0; i < 130; i += 2 { // every other one has a synced subtitle
		e.addSubRow(files[i], "download", "en", "in_sync", "")
	}
	r := e.browse("kind=movie&sort=title&limit=60")
	if len(r.Items) != 60 || r.Counts.NoSubs != 65 || r.Counts.All != 130 {
		t.Fatalf("items %d counts %+v", len(r.Items), r.Counts)
	}
	for i, it := range r.Items {
		want := "none"
		if i%2 == 0 {
			want = "ok"
		}
		if it.SubtitleStatus["en"] != want {
			t.Fatalf("item %d status %v, want %s", i, it.SubtitleStatus, want)
		}
	}
	f := e.browse("kind=movie&sort=title&filter=nosubs&limit=60&offset=60")
	if f.Total != 65 || len(f.Items) != 5 {
		t.Fatalf("filter page 2: total %d items %d", f.Total, len(f.Items))
	}
	_ = ids
}

func TestBackfillProbeColumns(t *testing.T) {
	e := newEnv(t)
	id, f := e.movie("Old", probeWithSubs(t, "eng", "nld"), "")
	_ = id
	e.mustExec(`UPDATE files SET sub_langs = NULL, video_width = NULL WHERE id = ?`, f)
	if err := subs.BackfillProbeColumns(context.Background(), e.db); err != nil {
		t.Fatal(err)
	}
	var langs string
	var w int
	if err := e.db.QueryRow(`SELECT sub_langs, video_width FROM files WHERE id = ?`, f).Scan(&langs, &w); err != nil {
		t.Fatal(err)
	}
	if langs != ",en,nl," || w == 0 {
		t.Fatalf("sub_langs %q width %d", langs, w)
	}
}

// The backfill never overwrites what the scanner wrote meanwhile: a file
// read as NULL but filled in between keeps the scanner's value.
func TestBackfillKeepsAConcurrentScannerValue(t *testing.T) {
	e := newEnv(t)
	_, f1 := e.movie("A", probeWithSubs(t, "eng"), "")
	_, f2 := e.movie("B", probeWithSubs(t, "eng"), "")
	e.mustExec(`UPDATE files SET sub_langs = NULL, video_width = NULL`)
	// The scanner fills B while the backfill writes A (after it read both).
	e.mustExec(`CREATE TEMP TRIGGER scanner AFTER UPDATE OF sub_langs ON files WHEN NEW.id = ` + itoa(f1) + `
		BEGIN UPDATE files SET sub_langs = ',xx,' WHERE id = ` + itoa(f2) + `; END`)
	if err := subs.BackfillProbeColumns(context.Background(), e.db); err != nil {
		t.Fatal(err)
	}
	var langs string
	if err := e.db.QueryRow(`SELECT sub_langs FROM files WHERE id = ?`, f2).Scan(&langs); err != nil || langs != ",xx," {
		t.Fatalf("sub_langs %q %v", langs, err)
	}
}

// A file whose probe has not been read yet (sub_langs NULL) is not counted
// as one without subtitles.
func TestNoSubsSkipsUnreadFiles(t *testing.T) {
	e := newEnv(t)
	e.subsOn()
	e.movie("Unread", probeH264, "")
	e.mustExec(`UPDATE files SET sub_langs = NULL`)
	if r := e.browse("kind=movie"); r.Counts.NoSubs != 0 {
		t.Fatalf("noSubs = %d", r.Counts.NoSubs)
	}
}

// Where a subtitle file is: next to the video, or in Yomi's data folder.
func TestDetailSubtitleLocation(t *testing.T) {
	e := newEnv(t)
	e.subsOn()
	id, fid := e.movie("Film", probeH264, "")
	var video string
	if err := e.db.QueryRow(`SELECT path FROM files WHERE id = ?`, fid).Scan(&video); err != nil {
		t.Fatal(err)
	}
	e.mustExec(`INSERT INTO subtitles(file_id, kind, path, language, status) VALUES(?, 'download', ?, 'nl', 'in_sync'),
		(?, 'download', '/config/subtitles/1/en.srt', 'en', 'in_sync')`, fid, filepath.Join(filepath.Dir(video), "Film.nl.srt"), fid)
	w := e.adminDo("GET", "/items/"+itoa(id), nil)
	wantStatus(t, w, 200)
	d := decodeBody[struct {
		Files []struct {
			SubtitleFiles []subFileResp `json:"subtitleFiles"`
		} `json:"files"`
	}](t, w)
	l := d.Files[0].SubtitleFiles
	e.mustExec(`UPDATE subtitles SET stored_reason = 'not_writable' WHERE language = 'en'`)
	l = decodeBody[struct {
		Files []struct {
			SubtitleFiles []subFileResp `json:"subtitleFiles"`
		} `json:"files"`
	}](t, e.adminDo("GET", "/items/"+itoa(id), nil)).Files[0].SubtitleFiles
	if len(l) != 2 || l[0].Location != "media" || l[1].Location != "data" || l[1].Reason != "not_writable" || l[0].Reason != "" {
		t.Fatalf("subtitleFiles = %+v", l)
	}
}

// countingDB opens path through a driver that counts the queries.
func countingDB(t *testing.T, path string, n *atomic.Int64) *sql.DB {
	t.Helper()
	probe, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	drv := probe.Driver()
	probe.Close()
	d := sql.OpenDB(countConnector{dsn: path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", drv: countDriver{drv, n}})
	t.Cleanup(func() { d.Close() })
	return d
}

type countConnector struct {
	dsn string
	drv driver.Driver
}

func (c countConnector) Connect(context.Context) (driver.Conn, error) { return c.drv.Open(c.dsn) }
func (c countConnector) Driver() driver.Driver                        { return c.drv }

type countDriver struct {
	driver.Driver
	n *atomic.Int64
}

func (d countDriver) Open(name string) (driver.Conn, error) {
	c, err := d.Driver.Open(name)
	return countConn{c, d.n}, err
}

type countConn struct {
	driver.Conn
	n *atomic.Int64
}

func (c countConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.n.Add(1)
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

// The number of queries of a browse page does not depend on the number of
// items on it (nor on the number of items in the library).
func TestBrowseQueryCountIsBounded(t *testing.T) {
	var n atomic.Int64
	e := newEnv(t, func(c *Config) {
		var path string
		var seq int
		var name string
		if err := c.DB.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
			t.Fatal(err)
		}
		c.DB, c.ReadDB = countingDB(t, path, &n), countingDB(t, path, &n)
	})
	e.subsOn()
	for i := 0; i < 90; i++ {
		_, f := e.movie("Movie "+itoa(int64(1000+i)), probeH264, "")
		e.addSubRow(f, "download", "en", "in_sync", "")
	}
	for i := 0; i < 70; i++ {
		s, s1, _ := e.series("Show " + itoa(int64(100+i)))
		e.addEpisode(s1, 1, 1, "S"+itoa(s)+"E1", probeH264, "")
		e.addEpisode(s1, 1, 2, "S"+itoa(s)+"E2", probeH264, "")
	}
	queries := func(q string) int64 {
		n.Store(0)
		e.browse(q)
		return n.Load()
	}
	for _, kind := range []string{"movie", "series"} {
		small, big := queries("kind="+kind+"&limit=5"), queries("kind="+kind+"&limit=60")
		if small != big || big < 3 || big > 25 {
			t.Fatalf("%s: %d queries for 5 items, %d for 60", kind, small, big)
		}
		if f := queries("kind=" + kind + "&limit=60&filter=nosubs"); f > 25 {
			t.Fatalf("%s nosubs: %d queries", kind, f)
		}
	}
}
