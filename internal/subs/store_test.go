package subs

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func newStore(t *testing.T) (*Store, *sql.DB, string) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return NewStore(d), d, t.TempDir()
}

func addFile(t *testing.T, d *sql.DB, id int64, path string) {
	t.Helper()
	if _, err := d.Exec(`INSERT OR IGNORE INTO libraries(id,kind,path) VALUES(1,'movies','/m')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT OR IGNORE INTO items(id,kind,library_id,title) VALUES(?,'movie',1,'x')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO files(id,item_id,path,size,mtime) VALUES(?,?,?,1,1)`, id, id, path); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, p string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(p, []byte("1\n00:00:01,000 --> 00:00:02,000\nhi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestSyncSidecars(t *testing.T) {
	ctx := context.Background()
	s, d, dir := newStore(t)
	addFile(t, d, 1, filepath.Join(dir, "A.mkv"))
	nl := filepath.Join(dir, "A.nl.srt")
	en := filepath.Join(dir, "A.en.srt")
	t0 := time.Unix(1_700_000_000, 0)
	touch(t, nl, t0)
	touch(t, en, t0)
	found := []Sidecar{{Path: nl, Language: "nl"}, {Path: en, Language: "en", Forced: true}}
	if err := s.SyncSidecars(ctx, 1, found); err != nil {
		t.Fatal(err)
	}
	got, err := s.ForFile(ctx, 1)
	if err != nil || len(got) != 2 {
		t.Fatalf("ForFile = %+v, %v", got, err)
	}
	if got[0].Kind != "sidecar" || got[0].Status != "unchecked" || got[0].WrittenByYomi || got[0].Language != "nl" || !got[1].Forced {
		t.Errorf("unexpected row %+v", got)
	}

	// The checker marks nl as in sync at its current mtime; a rescan keeps that.
	if _, err := d.Exec(`UPDATE subtitles SET status='in_sync', score=0.9, checked_mtime=? WHERE path=?`, t0.Unix(), nl); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncSidecars(ctx, 1, found); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ForFile(ctx, 1)
	if got[0].Status != "in_sync" || got[0].Score == nil || *got[0].Score != 0.9 {
		t.Errorf("unchanged sidecar lost its status: %+v", got[0])
	}

	// A changed file is checked again.
	touch(t, nl, t0.Add(time.Hour))
	if err := s.SyncSidecars(ctx, 1, found); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ForFile(ctx, 1)
	if got[0].Status != "unchecked" || got[0].Score != nil || got[0].CheckedMtime != 0 {
		t.Errorf("changed sidecar kept its status: %+v", got[0])
	}

	// Gone sidecars are removed, but Yomi's own rows stay.
	if _, err := d.Exec(`INSERT INTO subtitles(file_id,kind,path,language,written_by_yomi) VALUES(1,'download',?,'nl',1)`, filepath.Join(dir, "dl.srt")); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncSidecars(ctx, 1, found[:1]); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ForFile(ctx, 1)
	if len(got) != 2 || got[0].Path != nl || got[1].Kind != "download" {
		t.Errorf("after removal: %+v", got)
	}
	if err := s.SyncSidecars(ctx, 1, nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ForFile(ctx, 1)
	if len(got) != 1 || got[0].Kind != "download" {
		t.Errorf("after removing all sidecars: %+v", got)
	}
}

// A downloaded file next to the video is found by discovery too; it must stay
// Yomi's download row and not turn into a sidecar.
func TestSyncSidecarsKeepsOwnDownload(t *testing.T) {
	ctx := context.Background()
	s, d, dir := newStore(t)
	addFile(t, d, 1, filepath.Join(dir, "A.mkv"))
	p := filepath.Join(dir, "A.nl.srt")
	touch(t, p, time.Unix(1_700_000_000, 0))
	if _, err := d.Exec(`INSERT INTO subtitles(file_id,kind,path,language,written_by_yomi) VALUES(1,'download',?,'nl',1)`, p); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.SyncSidecars(ctx, 1, []Sidecar{{Path: p, Language: "nl"}}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.ForFile(ctx, 1)
	if len(got) != 1 || got[0].Kind != "download" || !got[0].WrittenByYomi {
		t.Errorf("got %+v", got)
	}
}

func TestForFiles(t *testing.T) {
	ctx := context.Background()
	s, d, dir := newStore(t)
	addFile(t, d, 1, filepath.Join(dir, "A.mkv"))
	addFile(t, d, 2, filepath.Join(dir, "B.mkv"))
	addFile(t, d, 3, filepath.Join(dir, "C.mkv"))
	for _, n := range []string{"A.nl.srt", "B.en.srt", "B.nl.srt"} {
		touch(t, filepath.Join(dir, n), time.Unix(1_700_000_000, 0))
	}
	for id, base := range map[int64]string{1: "A", 2: "B"} {
		found, err := DiscoverSidecars(filepath.Join(dir, base+".mkv"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SyncSidecars(ctx, id, found); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.ForFiles(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(m[1]) != 1 || len(m[2]) != 2 || len(m[3]) != 0 {
		t.Errorf("got %+v", m)
	}
	if m, err := s.ForFiles(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("empty: %+v, %v", m, err)
	}
}
