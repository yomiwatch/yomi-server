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
	want := []Source{{"chapters", true}, {"theintrodb", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default: %+v", got)
	}
	stored := func(string) (string, bool) {
		return `[{"id":"theintrodb","enabled":false},{"id":"gone","enabled":true},{"id":"chapters","enabled":true}]`, true
	}
	got = Sources(stored, []string{"theintrodb"})
	want = []Source{{"theintrodb", false}, {"chapters", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored: %+v", got)
	}
	got = Sources(stored, []string{"theintrodb", "other"})
	if len(got) != 3 || got[2] != (Source{"other", true}) {
		t.Fatalf("added: %+v", got)
	}
}
