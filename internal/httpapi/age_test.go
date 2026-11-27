package httpapi

import (
	"net/http"
	"testing"
)

func (e *env) rate(item int64, rating any) {
	e.t.Helper()
	if _, err := e.db.Exec(`UPDATE items SET rating = ? WHERE id = ?`, rating, item); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) limit(profile int64, maxAge any) {
	e.t.Helper()
	if _, err := e.db.Exec(`UPDATE profiles SET max_age = ? WHERE id = ?`, maxAge, profile); err != nil {
		e.t.Fatal(err)
	}
}

func TestPlayAgeRestricted(t *testing.T) {
	e := newEnv(t)
	_, sesTok, pid := e.tvSession()
	m16, _ := e.movie("Sixteen", probeH264, "")
	mNull, _ := e.movie("Unrated", probeH264, "")
	m12, _ := e.movie("Twelve", probeH264, "")
	e.rate(m16, 16)
	e.rate(m12, 12)
	e.limit(pid, 12)

	for _, item := range []int64{m16, mNull} {
		w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": 0}, withBearer(sesTok))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, "age_restricted")
		// The other TV routes act as if the title does not exist.
		wantStatus(t, e.do(e.h, "GET", "/api/v1/items/"+itoa(item), nil, withBearer(sesTok)), http.StatusNotFound)
		w = e.do(e.h, "PUT", "/api/v1/favorites/"+itoa(item), map[string]any{}, withBearer(sesTok))
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "item_not_found")
		w = e.do(e.h, "PUT", "/api/v1/progress/"+itoa(item), map[string]any{"positionS": 1, "durationS": 10}, withBearer(sesTok))
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "item_not_found")
	}
	if e.player.startCount() != 0 {
		t.Fatal("a restricted title was started")
	}
	e.play(sesTok, m12, 0)
}

func TestSubtitlesAgeRestricted(t *testing.T) {
	e := newEnv(t)
	_, sesTok, pid := e.tvSession()
	m16, f16 := e.movie("Sixteen", probeH264, "")
	m12, f12 := e.movie("Twelve", probeH264, "")
	e.rate(m16, 16)
	e.rate(m12, 12)

	_, _ = f16, f12
	// A session started before the limit was lowered: its subtitle is not
	// served any more (whether the session is still there or not).
	p16 := e.play(sesTok, m16, 0)
	e.limit(pid, 12)
	wantStatus(t, e.do(e.h, "GET", p16.subURL(2), nil), http.StatusNotFound)
	if e.subCalls() != 0 {
		t.Fatal("subtitle of a restricted title was converted")
	}
	p12 := e.play(sesTok, m12, 0)
	wantStatus(t, e.do(e.h, "GET", p12.subURL(2), nil), http.StatusOK)
}

func TestAgeLimitStopsRunningPlayback(t *testing.T) {
	e := newEnv(t)
	_, sesTok, pid := e.tvSession()
	m16, _ := e.movie("Sixteen", probeH264, "")
	m12, _ := e.movie("Twelve", probeH264, "")
	e.rate(m16, 16)
	e.rate(m12, 12)
	p16 := e.play(sesTok, m16, 0)
	// A second device of the same profile plays the 12 title.
	dev2 := e.pair("Bedroom")
	tok2 := e.selectProfile(dev2, pid)
	p12 := e.play(tok2, m12, 0)

	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(pid), map[string]any{"maxAge": 12}), http.StatusNoContent)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != p16.SessionID {
		t.Fatalf("stopped = %v, want [%s]", e.player.stopped, p16.SessionID)
	}
	w := e.do(e.h, "POST", "/api/v1/play/"+p16.SessionID+"/keepalive", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", p16.PlaylistURL, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", p12.PlaylistURL, nil), http.StatusOK)

	// Raising a title's rating above the limit stops it too.
	wantStatus(t, e.adminDo("PUT", "/items/"+itoa(m12)+"/rating", map[string]any{"rating": 14}), http.StatusOK)
	if len(e.player.stopped) != 2 || e.player.stopped[1] != p12.SessionID {
		t.Fatalf("stopped = %v, want also %s", e.player.stopped, p12.SessionID)
	}
}

// The age limit changes while the session starts: the new session must not
// survive the change.
func TestPlayAgeLimitSetDuringStart(t *testing.T) {
	e := newEnv(t)
	_, sesTok, pid := e.tvSession()
	m16, _ := e.movie("Sixteen", probeH264, "")
	e.rate(m16, 16)
	e.player.startHook = func() { e.limit(pid, 12) }

	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": m16, "startSeconds": 0}, withBearer(sesTok))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "age_restricted")
	if e.player.startCount() != 1 || len(e.player.stopped) != 1 {
		t.Fatalf("started %d, stopped %v", e.player.startCount(), e.player.stopped)
	}
	e.api.mu.Lock()
	n := len(e.api.plays)
	e.api.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d play records left", n)
	}
}

func TestServerProfilesCarryMaxAge(t *testing.T) {
	e := newEnv(t)
	limited := e.profile("Kid")
	free := e.profile("Adult")
	e.limit(limited, 12)
	devTok := e.pair("TV")
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(devTok))
	wantStatus(t, w, 200)
	body := decodeBody[struct {
		Profiles []map[string]any `json:"profiles"`
	}](t, w)
	got := map[int64]any{}
	for _, p := range body.Profiles {
		v, ok := p["maxAge"]
		if !ok {
			t.Fatalf("profile without maxAge: %v", p)
		}
		got[int64(p["id"].(float64))] = v
	}
	if got[limited] != float64(12) || got[free] != nil || len(got) != 2 {
		t.Fatalf("maxAge = %v", got)
	}
}

// The title page shows the rating as a badge: its age and the label in the
// server's rating country.
func TestItemDetailRatingLabel(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	m, _ := e.movie("Twelve", probeH264, "")
	e.rate(m, 13)
	e.db.Exec(`INSERT OR REPLACE INTO settings(key, value) VALUES('rating_country', 'US')`)
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(m), nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[struct {
		Rating      *int   `json:"rating"`
		RatingLabel string `json:"ratingLabel"`
		Video       *struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"video"`
	}](t, w)
	if got.Rating == nil || *got.Rating != 13 || got.RatingLabel != "PG-13" || got.Video == nil || got.Video.Height != 1080 {
		t.Fatalf("detail = %+v (video %+v)", got, got.Video)
	}
}
