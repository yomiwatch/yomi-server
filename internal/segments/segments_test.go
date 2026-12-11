package segments

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func fp(f float64) *float64 { return &f }

func setup(t *testing.T) (*sql.DB, int64) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for _, s := range []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'series','/m')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'movie',1,'M')`,
		`INSERT INTO files(id,item_id,path,size,mtime) VALUES(1,1,'/m/a.mkv',1,1)`,
	} {
		if _, err := d.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return d, 1
}

var both = []Source{{SourceChapters, true}, {SourceTheIntroDB, true}}

func TestMergeFirstSourceWins(t *testing.T) {
	d, id := setup(t)
	ctx := context.Background()
	now := time.Now()
	Replace(ctx, d, id, SourceChapters, []Segment{{Kind: KindIntro, StartS: 10, EndS: fp(60), Certain: true}}, "ok", now)
	Replace(ctx, d, id, SourceTheIntroDB, []Segment{
		{Kind: KindIntro, StartS: 20, EndS: fp(70)},
		{Kind: KindCredits, StartS: 900, EndS: nil, Certain: true},
	}, "ok", now)
	got, err := ForFile(ctx, d, id, 1000, both)
	if err != nil {
		t.Fatal(err)
	}
	want := []Public{{KindIntro, 10, fp(60), false}, {KindCredits, 900, nil, true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestMergeSkipsDisabledSource(t *testing.T) {
	d, id := setup(t)
	ctx := context.Background()
	Replace(ctx, d, id, SourceChapters, []Segment{{Kind: KindIntro, StartS: 10, EndS: fp(60), Certain: true}}, "ok", time.Now())
	Replace(ctx, d, id, SourceTheIntroDB, []Segment{{Kind: KindCredits, StartS: 900, Certain: true}}, "ok", time.Now())
	got, _ := ForFile(ctx, d, id, 1000, []Source{{SourceChapters, true}, {SourceTheIntroDB, false}})
	if len(got) != 1 || got[0].Kind != KindIntro {
		t.Fatalf("got %+v", got)
	}
}

func TestReplaceReplacesSource(t *testing.T) {
	d, id := setup(t)
	ctx := context.Background()
	Replace(ctx, d, id, SourceChapters, []Segment{{Kind: KindIntro, StartS: 10, EndS: fp(60)}}, "ok", time.Now())
	Replace(ctx, d, id, SourceChapters, nil, "none", time.Now())
	got, _ := ForFile(ctx, d, id, 1000, both)
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	var r string
	d.QueryRow(`SELECT result FROM segment_lookups WHERE file_id=1 AND source='chapters'`).Scan(&r)
	if r != "none" {
		t.Fatalf("result %q", r)
	}
}

func TestSane(t *testing.T) {
	cases := []struct {
		name string
		s    Segment
		ok   bool
	}{
		{"intro ok", Segment{Kind: KindIntro, StartS: 10, EndS: fp(60)}, true},
		{"intro ends past half", Segment{Kind: KindIntro, StartS: 10, EndS: fp(600)}, false},
		{"recap open end", Segment{Kind: KindRecap, StartS: 0}, false},
		{"credits before half", Segment{Kind: KindCredits, StartS: 400}, false},
		{"credits ok open", Segment{Kind: KindCredits, StartS: 900}, true},
		{"preview ok", Segment{Kind: KindPreview, StartS: 950, EndS: fp(1000)}, true},
		{"end before start", Segment{Kind: KindIntro, StartS: 60, EndS: fp(10)}, false},
		{"end equals start", Segment{Kind: KindIntro, StartS: 60, EndS: fp(60)}, false},
		{"end zero", Segment{Kind: KindIntro, StartS: 10, EndS: fp(0)}, false},
		{"past duration", Segment{Kind: KindCredits, StartS: 900, EndS: fp(1100)}, false},
		{"negative start", Segment{Kind: KindIntro, StartS: -1, EndS: fp(5)}, false},
	}
	for _, c := range cases {
		if got := Sane(c.s, 1000); got != c.ok {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestAuto(t *testing.T) {
	d, id := setup(t)
	ctx := context.Background()
	Replace(ctx, d, id, SourceChapters, []Segment{
		{Kind: KindRecap, StartS: 0, EndS: fp(30), Certain: true},
		{Kind: KindIntro, StartS: 40, EndS: fp(90), Certain: true},
		{Kind: KindCredits, StartS: 900, Certain: false},
	}, "ok", time.Now())
	got, _ := ForFile(ctx, d, id, 1000, both)
	auto := map[Kind]bool{}
	for _, p := range got {
		auto[p.Kind] = p.Auto
	}
	if !auto[KindRecap] || auto[KindIntro] || auto[KindCredits] || len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
}

func TestSegmentsCascadeWithFile(t *testing.T) {
	d, id := setup(t)
	Replace(context.Background(), d, id, SourceChapters, []Segment{{Kind: KindIntro, StartS: 1, EndS: fp(2)}}, "ok", time.Now())
	if _, err := d.Exec(`DELETE FROM files WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"segments", "segment_lookups"} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n)
		if n != 0 {
			t.Errorf("%s: %d rows left", tbl, n)
		}
	}
}

func TestSources(t *testing.T) {
	none := func(string) (string, bool) { return "", false }
	got := Sources(none, []string{"theintrodb"})
	want := []Source{{"chapters", true}, {"theintrodb", true}, {"audio", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default: %+v", got)
	}
	stored := func(string) (string, bool) {
		return `[{"id":"theintrodb","enabled":false},{"id":"gone","enabled":true},{"id":"chapters","enabled":true}]`, true
	}
	got = Sources(stored, []string{"theintrodb"})
	want = []Source{{"theintrodb", false}, {"chapters", true}, {"audio", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored: %+v", got)
	}
	got = Sources(stored, []string{"theintrodb", "other"})
	if len(got) != 4 || got[2] != (Source{"other", true}) || got[3] != (Source{"audio", true}) {
		t.Fatalf("added: %+v", got)
	}
}

func TestSourcesAppendsAudio(t *testing.T) {
	none := func(string) (string, bool) { return "", false }
	got := Sources(none, []string{"theintrodb"})
	want := []Source{{"chapters", true}, {"theintrodb", true}, {"audio", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default: %+v", got)
	}
	stored := func(string) (string, bool) {
		return `[{"id":"theintrodb","enabled":true},{"id":"chapters","enabled":false}]`, true
	}
	got = Sources(stored, []string{"theintrodb"})
	want = []Source{{"theintrodb", true}, {"chapters", false}, {"audio", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored: %+v", got)
	}
	audioFirst := func(string) (string, bool) {
		return `[{"id":"audio","enabled":false},{"id":"chapters","enabled":true}]`, true
	}
	got = Sources(audioFirst, nil)
	want = []Source{{"audio", false}, {"chapters", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("audio stored: %+v", got)
	}
}

func countRows(t *testing.T, d *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestForget(t *testing.T) {
	d, id := setup(t)
	ctx := context.Background()
	if _, err := d.Exec(`INSERT INTO files(id,item_id,path,size,mtime) VALUES(2,1,'/m/b.mkv',1,1)`); err != nil {
		t.Fatal(err)
	}
	for _, f := range []int64{id, 2} {
		Replace(ctx, d, f, SourceChapters, []Segment{{Kind: KindIntro, StartS: 10, EndS: fp(60), Certain: true}}, "found", time.Now())
		Replace(ctx, d, f, SourceTheIntroDB, nil, "not_found", time.Now())
	}
	if err := Forget(ctx, d, id); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, d, `SELECT COUNT(*) FROM segments WHERE file_id = 1`) + countRows(t, d, `SELECT COUNT(*) FROM segment_lookups WHERE file_id = 1`); n != 0 {
		t.Fatalf("file 1 kept %d rows", n)
	}
	if n := countRows(t, d, `SELECT COUNT(*) FROM segment_lookups WHERE file_id = 2`); n != 2 {
		t.Fatalf("file 2 lookups = %d", n)
	}
	if err := Forget(ctx, d); err != nil { // nothing to forget
		t.Fatal(err)
	}
}

// ForgetItem forgets the files of the item and of its seasons and episodes.
func TestForgetItem(t *testing.T) {
	d, _ := setup(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO items(id,kind,library_id,title) VALUES(10,'series',1,'S')`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season) VALUES(11,'season',10,1,'S1',1)`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season,episode) VALUES(12,'episode',11,1,'E1',1,1)`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season,episode) VALUES(13,'episode',10,1,'E2',0,2)`,
		`INSERT INTO files(id,item_id,path,size,mtime) VALUES(12,12,'/m/e1.mkv',1,1)`,
		`INSERT INTO files(id,item_id,path,size,mtime) VALUES(13,13,'/m/e2.mkv',1,1)`,
	} {
		if _, err := d.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []int64{1, 12, 13} {
		Replace(ctx, d, f, SourceTheIntroDB, nil, "gone", time.Now())
	}
	if err := ForgetItem(ctx, d, 10); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, d, `SELECT COUNT(*) FROM segment_lookups WHERE file_id IN (12, 13)`); n != 0 {
		t.Fatalf("episodes kept %d lookups", n)
	}
	if n := countRows(t, d, `SELECT COUNT(*) FROM segment_lookups WHERE file_id = 1`); n != 1 {
		t.Fatal("another item's lookup went")
	}
}

var introAudio = []Source{{SourceTheIntroDB, true}, {SourceAudio, true}}

func creditsStarts(t *testing.T, srcs map[string][]Segment) []Public {
	t.Helper()
	d, id := setup(t)
	ctx := context.Background()
	for src, segs := range srcs {
		if err := Replace(ctx, d, id, src, segs, "ok", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ForFile(ctx, d, id, 3000, introAudio)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestForFileCertainBeatsUnsure(t *testing.T) {
	got := creditsStarts(t, map[string][]Segment{
		SourceTheIntroDB: {{Kind: KindCredits, StartS: 2600}},
		SourceAudio:      {{Kind: KindCredits, StartS: 2620, Certain: true}},
	})
	want := []Public{{KindCredits, 2620, nil, true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestForFileUnsureWhenNoneCertain(t *testing.T) {
	got := creditsStarts(t, map[string][]Segment{
		SourceTheIntroDB: {{Kind: KindCredits, StartS: 2600}},
		SourceAudio:      {{Kind: KindCredits, StartS: 2620}},
	})
	want := []Public{{KindCredits, 2600, nil, false}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestForFileOrderAmongCertain(t *testing.T) {
	got := creditsStarts(t, map[string][]Segment{
		SourceTheIntroDB: {{Kind: KindCredits, StartS: 2600, Certain: true}},
		SourceAudio:      {{Kind: KindCredits, StartS: 2620, Certain: true}},
	})
	want := []Public{{KindCredits, 2600, nil, true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestForFileTwoIntroPartsOneSource(t *testing.T) {
	got := creditsStarts(t, map[string][]Segment{
		SourceTheIntroDB: {
			{Kind: KindIntro, StartS: 10, EndS: fp(40), Certain: true},
			{Kind: KindIntro, StartS: 100, EndS: fp(130), Certain: true},
		},
		SourceAudio: {{Kind: KindIntro, StartS: 12, EndS: fp(50), Certain: true}},
	})
	want := []Public{{KindIntro, 10, fp(40), false}, {KindIntro, 100, fp(130), false}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}
