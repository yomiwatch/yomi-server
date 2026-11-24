package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

func (e *env) metadataLanguage() string {
	e.t.Helper()
	w := e.adminDo("GET", "/settings", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[struct {
		MetadataLanguage string `json:"metadataLanguage"`
	}](e.t, w).MetadataLanguage
}

func (e *env) metadataMarker() string {
	e.t.Helper()
	var v string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'metadata_refetch'`).Scan(&v)
	return v
}

func TestMetadataLanguageSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// An install from before the setting has none stored: Dutch, as before.
	e.db.Exec(`DELETE FROM settings WHERE key = 'metadata_language'`)
	if l := e.metadataLanguage(); l != "nl-NL" {
		t.Fatalf("default metadataLanguage %q", l)
	}
	if l := e.api.MetadataLanguage(); l != "nl-NL" {
		t.Fatalf("MetadataLanguage() = %q", l)
	}
	for _, bad := range []any{"nl", "", "NL-nl", "nl_NL", "deu-DE", 12} {
		w := e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": bad})
		wantStatus(t, w, http.StatusBadRequest)
		if bad != 12 {
			wantError(t, w, "invalid_metadata_language")
		}
	}
	e.api.Wait()
	if n := e.matcher.metadataRefetchCount(); n != 0 {
		t.Fatalf("%d metadata re-fetches without a change", n)
	}

	w := e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "de-DE"})
	wantStatus(t, w, http.StatusOK)
	if l := decodeBody[struct {
		MetadataLanguage string `json:"metadataLanguage"`
		Language         string `json:"language"`
	}](t, w); l.MetadataLanguage != "de-DE" || l.Language == "de-DE" {
		t.Fatalf("after PUT: %+v", l)
	}
	e.api.Wait()
	if n := e.matcher.metadataRefetchCount(); n != 1 {
		t.Fatalf("%d metadata re-fetches after a change, want 1", n)
	}
	if n := e.matcher.refetchCount(); n != 0 {
		t.Fatalf("%d rating re-fetches after a language change", n)
	}
	if l := e.api.MetadataLanguage(); l != "de-DE" {
		t.Fatalf("MetadataLanguage() = %q", l)
	}
	if m := e.metadataMarker(); m != "" {
		t.Fatalf("marker after a finished re-fetch %q", m)
	}
	// The same language again, or only the admin screen's language: nothing to do.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "de-DE", "language": "en-US"}), http.StatusOK)
	e.api.Wait()
	if n := e.matcher.metadataRefetchCount(); n != 1 {
		t.Fatalf("%d metadata re-fetches, want still 1", n)
	}
}

func TestSetupMetadataLanguage(t *testing.T) {
	for _, c := range []struct{ name, language, acceptLanguage, want string }{
		{"dutch", "nl", "", "nl-NL"},
		{"english", "en", "nl-NL", "en-US"},
		{"browser dutch", "", "nl-BE,nl;q=0.9", "nl-NL"},
		{"browser german", "", "de-DE", "en-US"},
		{"nothing", "", "", "en-US"},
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
			if got := e.metadataLanguage(); got != c.want {
				t.Fatalf("metadataLanguage %q, want %q", got, c.want)
			}
			e.api.Wait()
			if n := e.matcher.metadataRefetchCount(); n != 0 {
				t.Fatalf("%d metadata re-fetches at setup", n)
			}
		})
	}
}

// An interrupted re-fetch resumes from its marker: at startup, after the
// next enrichment and when a TMDB key is set.
func TestMetadataRefetchResumes(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.matcher.mdRefetchHook = func(ctx context.Context, after int64, save func(int64) error) error {
		if err := save(50); err != nil {
			return err
		}
		return tmdb.ErrNoKey
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "fr-FR"}), http.StatusOK)
	e.api.Wait()
	if m := e.metadataMarker(); m != `{"language":"fr-FR","after":50}` {
		t.Fatalf("marker after the interruption %q", m)
	}

	// Still failing (TMDB down): the marker stays.
	e.matcher.mdRefetchHook = func(ctx context.Context, after int64, save func(int64) error) error {
		return errors.New("TMDB down")
	}
	e.api.ResumeMetadataRefetch()
	e.api.Wait()
	if m := e.metadataMarker(); m != `{"language":"fr-FR","after":50}` {
		t.Fatalf("marker after a failure %q", m)
	}

	// After an admin scan's enrichment.
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	e.api.Wait()
	// When a TMDB key is set.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"tmdbKey": "abc"}), http.StatusOK)
	e.api.Wait()
	e.matcher.mdRefetchHook = nil
	e.api.ResumeMetadataRefetch()
	e.api.Wait()
	if got := fmt.Sprint(e.matcher.metadataRefetchAfters()); got != "[0 50 50 50 50]" {
		t.Fatalf("re-fetch calls after %s", got)
	}
	if m := e.metadataMarker(); m != "" {
		t.Fatalf("marker after finishing %q", m)
	}
	// Nothing to resume.
	e.api.ResumeMetadataRefetch()
	e.api.Wait()
	if n := e.matcher.metadataRefetchCount(); n != 5 {
		t.Fatalf("%d re-fetches", n)
	}

	// A marker for another language starts over with the current one.
	e.db.Exec(`INSERT INTO settings(key, value) VALUES('metadata_refetch', '{"language":"de-DE","after":9}')`)
	e.api.ResumeMetadataRefetch()
	e.api.Wait()
	if got := fmt.Sprint(e.matcher.metadataRefetchAfters()); got != "[0 50 50 50 50 0]" {
		t.Fatalf("re-fetch calls after %s", got)
	}
}

// A second change while texts are being fetched again stops the first
// re-fetch and starts over; the late save of the old one is ignored.
func TestMetadataLanguageChangeRestartsRefetch(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	first := make(chan func(int64) error, 1)
	e.matcher.mdRefetchHook = func(ctx context.Context, after int64, save func(int64) error) error {
		if e.api.MetadataLanguage() == "de-DE" {
			first <- save
			<-ctx.Done()
			return ctx.Err()
		}
		return errors.New("TMDB down")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "de-DE"}), http.StatusOK)
	save := <-first
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "fr-FR"}), http.StatusOK)
	e.api.Wait()
	save(99)
	if m := e.metadataMarker(); m != `{"language":"fr-FR","after":0}` {
		t.Fatalf("marker %q", m)
	}
}

func TestStatusMetadataRefetch(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.matcher.mu.Lock()
	e.matcher.mdDone, e.matcher.mdTotal, e.matcher.mdRunning = 3, 10, true
	e.matcher.mu.Unlock()
	w := e.adminDo("GET", "/status", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[struct {
		MetadataRefetch struct {
			Running     bool `json:"running"`
			Done, Total int
		} `json:"metadataRefetch"`
	}](t, w)
	if r := got.MetadataRefetch; !r.Running || r.Done != 3 || r.Total != 10 {
		t.Fatalf("metadataRefetch %+v", r)
	}
}

// The setup can choose the metadata language and the rating country; the
// household name keeps following the admin screen's language.
func TestSetupLanguageAndRegion(t *testing.T) {
	e := newEnv(t)
	body := map[string]string{"serverName": "Yomi", "username": "admin", "password": "secret-password",
		"language": "nl", "metadataLanguage": "de-DE", "ratingCountry": "be"}
	w := e.do(e.admin, "POST", "/admin/api/v1/setup", body)
	wantStatus(t, w, http.StatusCreated)
	e.adminCookie = cookieFrom(t, w)
	if l, c := e.metadataLanguage(), e.ratingCountry(); l != "de-DE" || c != "BE" {
		t.Fatalf("metadataLanguage %q ratingCountry %q", l, c)
	}
	var name string
	e.db.QueryRow(`SELECT name FROM households WHERE id = 1`).Scan(&name)
	if name != "Thuis" {
		t.Fatalf("household %q", name)
	}
	e.api.Wait()
	if n, m := e.matcher.metadataRefetchCount(), e.matcher.refetchCount(); n != 0 || m != 0 {
		t.Fatalf("re-fetches at setup: %d metadata, %d ratings", n, m)
	}
}

// Invalid choices are refused before anything is created, so the setup
// can be sent again.
func TestSetupRefusesInvalidLanguageAndRegion(t *testing.T) {
	e := newEnv(t)
	base := map[string]any{"serverName": "Yomi", "username": "admin", "password": "secret-password", "language": "en"}
	with := func(k string, v any) map[string]any {
		b := map[string]any{k: v}
		for k, v := range base {
			b[k] = v
		}
		return b
	}
	for _, c := range []struct {
		field string
		value any
		code  string
	}{
		{"metadataLanguage", "de", "invalid_metadata_language"},
		{"metadataLanguage", "", "invalid_metadata_language"},
		{"ratingCountry", "SE", "invalid_rating_country"},
		{"ratingCountry", "", "invalid_rating_country"},
	} {
		w := e.do(e.admin, "POST", "/admin/api/v1/setup", with(c.field, c.value))
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d administrators after refused setups", n)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/setup", base)
	wantStatus(t, w, http.StatusCreated)
	e.adminCookie = cookieFrom(t, w)
	if l, c := e.metadataLanguage(), e.ratingCountry(); l != "en-US" || c != "US" {
		t.Fatalf("defaults: metadataLanguage %q ratingCountry %q", l, c)
	}
}

// The setup page offers the rating countries before anyone is signed in.
func TestRatingSystemsOpenForSetup(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.admin, "GET", "/admin/api/v1/rating-systems", nil)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[[]ratingSystemResp](t, w); len(got) == 0 || got[0].Country != "NL" {
		t.Fatalf("rating systems %+v", got)
	}
}
