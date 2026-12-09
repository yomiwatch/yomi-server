package opensubtitles

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

type fakeAPI struct {
	logins    int
	searches  []Query
	downloads []int64
	hash      []Candidate
	tmdb      []Candidate
	err       error
	quota     Quota
}

func (f *fakeAPI) Login(context.Context, string, string) error { f.logins++; return f.err }
func (f *fakeAPI) Search(_ context.Context, q Query) ([]Candidate, error) {
	f.searches = append(f.searches, q)
	if f.err != nil {
		return nil, f.err
	}
	if q.MovieHash != "" {
		return f.hash, nil
	}
	return f.tmdb, nil
}
func (f *fakeAPI) Download(_ context.Context, id int64) ([]byte, Quota, error) {
	f.downloads = append(f.downloads, id)
	return []byte("srt"), f.quota, f.err
}
func (f *fakeAPI) UserInfo(context.Context) (Quota, error) { return Quota{Remaining: 17}, f.err }

var cfg = subprovider.Config{"username": "u", "password": "p"}

func newFake(f *fakeAPI) *Provider { return ProviderFor(func() API { return f }, true) }

func refs(cs []subprovider.Candidate) []string {
	var r []string
	for _, c := range cs {
		r = append(r, c.Ref)
	}
	return r
}

// A hash hit in the language: TMDB is not asked.
func TestProviderSearchHashHitOnly(t *testing.T) {
	f := &fakeAPI{hash: []Candidate{{FileID: 1, Language: "nl"}}, // marked: found by the hash
		tmdb: []Candidate{{FileID: 2, Language: "nl"}}}
	got, err := newFake(f).Search(context.Background(), cfg, subprovider.Query{Language: "nl", Kind: "movie", Hash: "abc", TMDBID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(refs(got), []string{"1"}) || !got[0].HashMatch || len(f.searches) != 1 {
		t.Fatalf("got %+v, %d searches", got, len(f.searches))
	}
}

// Hash hits only in another language: TMDB is searched too.
func TestProviderSearchHashThenTMDB(t *testing.T) {
	f := &fakeAPI{hash: []Candidate{{FileID: 9, Language: "en", HashMatch: true}},
		tmdb: []Candidate{{FileID: 2, Language: "nl"}, {FileID: 3, Language: "en"}}}
	got, err := newFake(f).Search(context.Background(), cfg, subprovider.Query{Language: "nl", Kind: "movie", Hash: "abc", TMDBID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(refs(got), []string{"2"}) || got[0].HashMatch || len(f.searches) != 2 {
		t.Fatalf("got %+v, %d searches", got, len(f.searches))
	}
}

func TestProviderSearchEpisodeUsesParent(t *testing.T) {
	f := &fakeAPI{}
	_, err := newFake(f).Search(context.Background(), cfg, subprovider.Query{Language: "nl", Kind: "episode", ParentTMDBID: 5, Season: 1, Episode: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := []Query{{ParentTMDBID: 5, Season: 1, Episode: 2, Languages: []string{"nl"}}}
	if !reflect.DeepEqual(f.searches, want) {
		t.Fatalf("searches %+v", f.searches)
	}
}

func TestProviderSearchNothingToAsk(t *testing.T) {
	f := &fakeAPI{}
	got, err := newFake(f).Search(context.Background(), cfg, subprovider.Query{Language: "nl", Kind: "movie"})
	if got != nil || err != nil || len(f.searches) != 0 || f.logins != 0 {
		t.Fatalf("got %v %v, %d searches", got, err, len(f.searches))
	}
}

func TestProviderLogsInOncePerCredentials(t *testing.T) {
	f := &fakeAPI{}
	p := newFake(f)
	q := subprovider.Query{Language: "nl", Kind: "movie", TMDBID: 7}
	for i := 0; i < 2; i++ {
		if _, err := p.Search(context.Background(), cfg, q); err != nil {
			t.Fatal(err)
		}
	}
	if f.logins != 1 {
		t.Fatalf("logins %d, want 1", f.logins)
	}
	if _, err := p.Search(context.Background(), subprovider.Config{"username": "u", "password": "other"}, q); err != nil {
		t.Fatal(err)
	}
	if f.logins != 2 {
		t.Fatalf("logins %d, want 2", f.logins)
	}
}

func TestProviderNotConfigured(t *testing.T) {
	f := &fakeAPI{}
	_, err := newFake(f).Search(context.Background(), subprovider.Config{"username": "u"}, subprovider.Query{Language: "nl", Kind: "movie", TMDBID: 7})
	if !errors.Is(err, subprovider.ErrNotConfigured) || f.logins != 0 || len(f.searches) != 0 {
		t.Fatalf("err %v", err)
	}
}

func TestProviderDownload(t *testing.T) {
	f := &fakeAPI{quota: Quota{Remaining: 9, Counted: true}}
	p := newFake(f)
	data, q, err := p.Download(context.Background(), cfg, subprovider.Candidate{Ref: "42"})
	if err != nil || string(data) != "srt" || q.Remaining != 9 || !q.Counted || !reflect.DeepEqual(f.downloads, []int64{42}) {
		t.Fatalf("%q %+v %v %v", data, q, err, f.downloads)
	}
	if _, _, err := p.Download(context.Background(), cfg, subprovider.Candidate{Ref: "x"}); err == nil || len(f.downloads) != 1 {
		t.Fatalf("bad ref: err %v", err)
	}
}

func TestProviderErrorsMapped(t *testing.T) {
	for _, e := range []error{subprovider.ErrQuota, subprovider.ErrUnauthorized, subprovider.ErrUnavailable} {
		var in error
		switch e {
		case subprovider.ErrQuota:
			in = ErrQuota
		case subprovider.ErrUnauthorized:
			in = ErrUnauthorized
		default:
			in = ErrUnavailable
		}
		f := &fakeAPI{err: in}
		_, _, err := newFake(f).Download(context.Background(), cfg, subprovider.Candidate{Ref: "1"})
		if !errors.Is(err, e) || !errors.Is(err, in) {
			t.Errorf("%v: got %v", e, err)
		}
	}
}

func TestProviderTest(t *testing.T) {
	f := &fakeAPI{}
	p := newFake(f)
	n, err := p.Test(context.Background(), cfg)
	if err != nil || n == nil || *n != 17 || f.logins != 1 {
		t.Fatalf("%v %v", n, err)
	}
	// Every Test logs in, also with the same settings.
	if _, err := p.Test(context.Background(), cfg); err != nil || f.logins != 2 {
		t.Fatalf("second test: %v, logins %d", err, f.logins)
	}
	// A search after a good Test uses its session.
	if _, err := p.Search(context.Background(), cfg, subprovider.Query{Language: "nl", Kind: "movie", TMDBID: 7}); err != nil || f.logins != 2 {
		t.Fatalf("search: %v, logins %d", err, f.logins)
	}
}

// A failed Test leaves the session of the runs alone.
func TestProviderFailedTestKeepsTheSession(t *testing.T) {
	good, bad := &fakeAPI{}, &fakeAPI{err: ErrUnauthorized}
	apis := []API{good, bad}
	p := ProviderFor(func() API { a := apis[0]; apis = apis[1:]; return a }, true)
	q := subprovider.Query{Language: "nl", Kind: "movie", TMDBID: 7}
	if _, err := p.Search(context.Background(), cfg, q); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Test(context.Background(), cfg); !errors.Is(err, subprovider.ErrUnauthorized) {
		t.Fatalf("test: %v", err)
	}
	if _, err := p.Search(context.Background(), cfg, q); err != nil || good.logins != 1 || len(good.searches) != 2 {
		t.Fatalf("search after: %v, logins %d, searches %d", err, good.logins, len(good.searches))
	}
}

func TestNewProviderAvailable(t *testing.T) {
	if NewProvider("", "ua").Available() || !NewProvider("k", "ua").Available() {
		t.Fatal("Available must follow the key")
	}
}

func TestProviderWithoutAccount(t *testing.T) {
	f := &fakeAPI{quota: Quota{Remaining: 4, Counted: true}}
	p := newFake(f)
	none := subprovider.Config{}
	if _, err := p.Search(context.Background(), none, subprovider.Query{Language: "nl", Kind: "movie", TMDBID: 7}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Download(context.Background(), none, subprovider.Candidate{Ref: "42"}); err != nil {
		t.Fatal(err)
	}
	if f.logins != 0 || len(f.searches) != 1 || len(f.downloads) != 1 {
		t.Fatalf("logins %d searches %d downloads %d", f.logins, len(f.searches), len(f.downloads))
	}
	// Nothing to test without an account: no login, remaining unknown.
	if n, err := p.Test(context.Background(), none); n != nil || err != nil || f.logins != 0 {
		t.Fatalf("test: %v %v, logins %d", n, err, f.logins)
	}
	// A password without a user name is a mistake, not "no account".
	if _, err := p.Test(context.Background(), subprovider.Config{"password": "p"}); !errors.Is(err, subprovider.ErrNotConfigured) {
		t.Fatalf("password only: %v", err)
	}
}
