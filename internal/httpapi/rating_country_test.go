package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

type ratingSystemResp struct {
	Country string `json:"country"`
	Name    string `json:"name"`
	Levels  []struct {
		Label string `json:"label"`
		Age   int    `json:"age"`
	} `json:"levels"`
}

func TestRatingSystems(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("GET", "/rating-systems", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[[]ratingSystemResp](t, w)
	var countries string
	for _, s := range got {
		countries += s.Country + " "
	}
	if countries != "NL US GB DE FR BE " {
		t.Fatalf("countries %q", countries)
	}
	nl := got[0]
	if nl.Name != "Kijkwijzer" || len(nl.Levels) != 7 || nl.Levels[0].Label != "AL" || nl.Levels[0].Age != 0 || nl.Levels[6].Age != 18 {
		t.Fatalf("NL %+v", nl)
	}
}

// Ratings and age limits accept the ages of every supported system.
func TestRatingAgesOfOtherSystems(t *testing.T) {
	e := newEnv(t)
	m, _ := e.movie("Alpha", probeH264, "")
	wantStatus(t, e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{"rating": 13}), http.StatusOK)
	wantStatus(t, e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{"rating": 15}), http.StatusOK)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": "Kid", "maxAge": 7})
	wantStatus(t, w, http.StatusCreated)
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Teen", "maxAge": 17})
	wantStatus(t, w, http.StatusCreated)
}

func (e *env) ratingCountry() string {
	e.t.Helper()
	w := e.adminDo("GET", "/settings", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[struct {
		RatingCountry string `json:"ratingCountry"`
	}](e.t, w).RatingCountry
}

func TestRatingCountrySetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// None stored (setup stores one; servers set up before rating countries
	// got NL stored by migration v14): the default, US.
	e.db.Exec(`DELETE FROM settings WHERE key = 'rating_country'`)
	if c := e.ratingCountry(); c != "US" {
		t.Fatalf("default ratingCountry %q", c)
	}
	if c := e.api.RatingCountry(); c != "US" {
		t.Fatalf("RatingCountry() = %q", c)
	}
	for _, bad := range []any{"SE", "", "NLD", 12, nil} {
		w := e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": bad})
		if bad == nil { // null is "absent"
			wantStatus(t, w, http.StatusOK)
			continue
		}
		wantStatus(t, w, http.StatusBadRequest)
		if bad != 12 {
			wantError(t, w, "invalid_rating_country")
		}
	}
	if e.matcher.refetchCount() != 0 {
		t.Fatal("ratings re-fetched without a change")
	}

	w := e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "gb"})
	wantStatus(t, w, http.StatusOK)
	if c := decodeBody[struct {
		RatingCountry string `json:"ratingCountry"`
	}](t, w).RatingCountry; c != "GB" {
		t.Fatalf("after PUT: %q", c)
	}
	e.api.Wait()
	if n := e.matcher.refetchCount(); n != 1 {
		t.Fatalf("%d re-fetches after a change, want 1", n)
	}
	if c := e.api.RatingCountry(); c != "GB" {
		t.Fatalf("RatingCountry() = %q", c)
	}
	// The same country again: nothing to do.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "GB"}), http.StatusOK)
	e.api.Wait()
	if n := e.matcher.refetchCount(); n != 1 {
		t.Fatalf("%d re-fetches, want still 1", n)
	}
}

// A second change while ratings are being re-fetched stops the first
// re-fetch and starts over with the new country.
func TestRatingCountryChangeRestartsRefetch(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	var cancelled []string
	started := make(chan string, 2)
	e.matcher.refetchHook = func(ctx context.Context, _ int64, _ func(int64, []int64) error) error {
		c := e.api.RatingCountry()
		started <- c
		if c == "DE" {
			<-ctx.Done()
			mu.Lock()
			cancelled = append(cancelled, c)
			mu.Unlock()
			return ctx.Err()
		}
		return nil
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "DE"}), http.StatusOK)
	if c := <-started; c != "DE" {
		t.Fatalf("first re-fetch for %q", c)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "FR"}), http.StatusOK)
	if c := <-started; c != "FR" {
		t.Fatalf("second re-fetch for %q", c)
	}
	e.api.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(cancelled) != 1 {
		t.Fatalf("cancelled %v", cancelled)
	}
}

func TestSetupLanguageDefaults(t *testing.T) {
	for _, c := range []struct {
		name, language, acceptLanguage string
		country, household             string
	}{
		{"dutch", "nl", "", "NL", "Thuis"},
		{"english", "en", "nl-NL,nl;q=0.9", "US", "Home"},
		{"dutch region", "nl-BE", "", "NL", "Thuis"},
		{"browser dutch", "", "nl-NL,nl;q=0.9,en;q=0.8", "NL", "Thuis"},
		{"browser german", "", "de-DE", "US", "Home"},
		{"nothing", "", "", "US", "Home"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			body := map[string]string{"serverName": "Yomi", "username": "admin", "password": "secret-password"}
			if c.language != "" {
				body["language"] = c.language
			}
			var opts []reqOpt
			if c.acceptLanguage != "" {
				opts = append(opts, withHeader("Accept-Language", c.acceptLanguage))
			}
			w := e.do(e.h, "POST", "/admin/api/v1/setup", body, opts...)
			wantStatus(t, w, http.StatusCreated)
			e.adminCookie = cookieFrom(t, w)
			if got := e.ratingCountry(); got != c.country {
				t.Errorf("ratingCountry %q, want %q", got, c.country)
			}
			var name string
			e.db.QueryRow(`SELECT name FROM households WHERE id = 1`).Scan(&name)
			if name != c.household {
				t.Errorf("household %q, want %q", name, c.household)
			}
		})
	}
}

// A household the admin renamed before setting up (not possible through
// the API, but after a reinstall of the admin) keeps its name.
func TestSetupKeepsRenamedHousehold(t *testing.T) {
	e := newEnv(t)
	e.db.Exec(`UPDATE households SET name = 'Cabin' WHERE id = 1`)
	body := map[string]string{"serverName": "Yomi", "username": "admin", "password": "secret-password", "language": "nl"}
	wantStatus(t, e.do(e.h, "POST", "/admin/api/v1/setup", body), http.StatusCreated)
	var name string
	e.db.QueryRow(`SELECT name FROM households WHERE id = 1`).Scan(&name)
	if name != "Cabin" {
		t.Fatalf("household %q", name)
	}
}

func (e *env) refetchMarker() string {
	e.t.Helper()
	var v string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'rating_refetch'`).Scan(&v)
	return v
}

// A re-fetch keeps a marker (country and resume point) in the settings
// until it is done, so an interrupted one resumes: at startup and after
// the next enrichment.
func TestRatingRefetchResumes(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// Interrupted (no key) after the first batch.
	e.matcher.refetchHook = func(ctx context.Context, after int64, save func(int64, []int64) error) error {
		if err := save(50, nil); err != nil {
			return err
		}
		return tmdb.ErrNoKey
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "DE"}), http.StatusOK)
	e.api.Wait()
	if m := e.refetchMarker(); m != `{"country":"DE","after":50}` {
		t.Fatalf("marker after the interruption %q", m)
	}

	e.matcher.refetchHook = nil
	e.api.ResumeRatingRefetch()
	e.api.Wait()
	if got := fmt.Sprint(e.matcher.refetchAfter); got != "[0 50]" {
		t.Fatalf("refetch calls after %s", got)
	}
	if m := e.refetchMarker(); m != "" {
		t.Fatalf("marker after finishing %q", m)
	}
	// Nothing to resume.
	e.api.ResumeRatingRefetch()
	e.api.Wait()
	if n := e.matcher.refetchCount(); n != 2 {
		t.Fatalf("%d re-fetches", n)
	}

	// The marker of an upgrade (v7), resumed after an admin scan's
	// enrichment.
	e.db.Exec(`INSERT INTO settings(key, value) VALUES('rating_refetch', '{"country":"DE","after":7}')`)
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	e.api.Wait()
	if got := fmt.Sprint(e.matcher.refetchAfter); got != "[0 50 7]" {
		t.Fatalf("refetch calls after %s", got)
	}

	// A marker for another country (should not happen) starts over with
	// the current one.
	e.db.Exec(`INSERT INTO settings(key, value) VALUES('rating_refetch', '{"country":"FR","after":9}')`)
	e.api.ResumeRatingRefetch()
	e.api.Wait()
	if got := fmt.Sprint(e.matcher.refetchAfter); got != "[0 50 7 0]" {
		t.Fatalf("refetch calls after %s", got)
	}
}

// A newer country change replaces the marker of the running re-fetch,
// which can no longer write it.
func TestRatingRefetchMarkerReplaced(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	first := make(chan func(int64, []int64) error, 1)
	e.matcher.refetchHook = func(ctx context.Context, after int64, save func(int64, []int64) error) error {
		if e.api.RatingCountry() == "DE" {
			first <- save
			<-ctx.Done()
			return ctx.Err()
		}
		return errors.New("TMDB down")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "DE"}), http.StatusOK)
	save := <-first
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "FR"}), http.StatusOK)
	e.api.Wait()
	save(99, nil) // the old re-fetch, late
	if m := e.refetchMarker(); m != `{"country":"FR","after":0}` {
		t.Fatalf("marker %q", m)
	}
}

// Setting a TMDB key resumes a re-fetch that stopped for lack of one.
func TestRatingRefetchResumesWithKey(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.db.Exec(`INSERT INTO settings(key, value) VALUES('rating_refetch', '{"country":"US","after":3}')`)
	e.db.Exec(`INSERT INTO settings(key, value) VALUES('rating_country', 'US')`)
	wantStatus(t, e.adminDo("PUT", "/providers/tmdb", map[string]any{"fields": map[string]string{"key": "abc"}}), http.StatusOK)
	e.api.Wait()
	if got := fmt.Sprint(e.matcher.refetchAfter); got != "[3]" {
		t.Fatalf("refetch calls after %s", got)
	}
}

// A resume that races with a country change never replaces the newer
// re-fetch: afterwards the marker is for the current country.
func TestRatingRefetchResumeRacesCountryChange(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// Every re-fetch fails, so its marker stays.
	e.matcher.refetchHook = func(ctx context.Context, after int64, save func(int64, []int64) error) error {
		return errors.New("TMDB down")
	}
	countries := []string{"DE", "FR", "GB", "BE"}
	for i := range 40 {
		c := countries[i%len(countries)]
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": c})
		}()
		go func() {
			defer wg.Done()
			e.api.ResumeRatingRefetch()
		}()
		wg.Wait()
		e.api.Wait()
		var m struct {
			Country string `json:"country"`
		}
		json.Unmarshal([]byte(e.refetchMarker()), &m)
		if cur := e.api.RatingCountry(); m.Country != cur {
			t.Fatalf("round %d: marker for %q, current country %q", i, m.Country, cur)
		}
	}
}

// The same, deterministic: the country changes while a resume has read the
// old marker.
func TestRatingRefetchStaleResume(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.matcher.refetchHook = func(ctx context.Context, after int64, save func(int64, []int64) error) error {
		return errors.New("TMDB down")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "DE"}), http.StatusOK)
	e.api.Wait()
	put := make(chan struct{})
	resumeTestHook = func() {
		resumeTestHook = nil
		go func() {
			defer close(put)
			e.adminDo("PUT", "/settings", map[string]any{"ratingCountry": "FR"})
		}()
		time.Sleep(200 * time.Millisecond) // the change goes through now, unless it waits for the resume
	}
	t.Cleanup(func() { resumeTestHook = nil })
	e.api.ResumeRatingRefetch()
	<-put
	e.api.Wait()
	if m := e.refetchMarker(); m != `{"country":"FR","after":0}` {
		t.Fatalf("marker %q, want the FR re-fetch's", m)
	}
}
