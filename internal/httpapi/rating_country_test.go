package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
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
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1/rating-systems", nil), http.StatusUnauthorized)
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
	// An install from before rating countries has none stored: NL.
	e.db.Exec(`DELETE FROM settings WHERE key = 'rating_country'`)
	if c := e.ratingCountry(); c != "NL" {
		t.Fatalf("default ratingCountry %q", c)
	}
	if c := e.api.RatingCountry(); c != "NL" {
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
	e.matcher.refetchHook = func(ctx context.Context) error {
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
			w := e.do(e.admin, "POST", "/admin/api/v1/setup", body, opts...)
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
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/setup", body), http.StatusCreated)
	var name string
	e.db.QueryRow(`SELECT name FROM households WHERE id = 1`).Scan(&name)
	if name != "Cabin" {
		t.Fatalf("household %q", name)
	}
}
