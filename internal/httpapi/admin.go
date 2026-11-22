package httpapi

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultPasswordIterations = 600000
	passwordSaltLen           = 16
	passwordKeyLen            = 32
	minPasswordLen            = 8
	maxPasswordLen            = 1024
	loginLimit                = 5 // pogingen per IP per minuut
	setupLimit                = 5 // pogingen per IP per minuut

	adminCookie     = "yomi_admin"
	adminCookiePath = "/admin"
	adminSessionTTL = 30 * 24 * time.Hour
	passwordKey     = "admin_password" // in settings
)

// passwordIterations is het aantal PBKDF2-iteraties; alleen tests verlagen dit.
var passwordIterations = defaultPasswordIterations

// adminSessions houdt de beheersessies bij, op sha256 van het cookie.
type adminSessions struct {
	mu sync.Mutex
	m  map[string]time.Time // hash → verloopt
}

func hashSecret(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (s *adminSessions) create(now time.Time) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(b[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.m {
		if !now.Before(exp) {
			delete(s.m, k)
		}
	}
	s.m[hashSecret(tok)] = now.Add(adminSessionTTL)
	return tok, nil
}

func (s *adminSessions) valid(tok string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.m[hashSecret(tok)]
	return ok && now.Before(exp)
}

func (s *adminSessions) remove(tok string) {
	s.mu.Lock()
	delete(s.m, hashSecret(tok))
	s.mu.Unlock()
}

// hashPassword geeft "pbkdf2-sha256$<iteraties>$<salt>$<sleutel>" (base64).
func hashPassword(pw string) (string, error) {
	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, passwordIterations, passwordKeyLen)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", passwordIterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

func checkPassword(stored, pw string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// AdminHandler geeft de handler van de beheer-API (/admin/api/v1/...).
// Alleen de eigen sessiecookie geeft toegang; apparaat- en sessietokens
// van de tv (ook van een beheerdersprofiel) worden nooit geaccepteerd.
// Geen CORS-headers. Tegen CSRF: SameSite=Strict en elk wijzigend verzoek
// moet Content-Type: application/json hebben (dat kan een formulier op een
// andere site niet sturen zonder preflight). Tegen DNS-rebinding: alleen
// bekende Host-waarden (zie allowedAdminHost). X-Forwarded-For telt hier
// nooit; limieten gelden per verbindingsadres.
func (a *API) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	open := func(h http.HandlerFunc) http.Handler { return h }
	auth := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	const p = "/admin/api/v1"

	mux.Handle("GET "+p+"/setup", open(a.setupStatus))
	mux.Handle("POST "+p+"/setup", open(a.setup))
	mux.Handle("POST "+p+"/login", open(a.login))
	mux.Handle("POST "+p+"/logout", auth(a.logout))

	mux.Handle("GET "+p+"/libraries", auth(a.listLibraries))
	mux.Handle("POST "+p+"/libraries", auth(a.createLibrary))
	mux.Handle("PUT "+p+"/libraries/{id}", auth(a.updateLibrary))
	mux.Handle("DELETE "+p+"/libraries/{id}", auth(a.deleteLibrary))
	mux.Handle("POST "+p+"/libraries/{id}/scan", auth(a.scanLibrary))
	mux.Handle("GET "+p+"/unmatched", auth(a.listUnmatched))
	mux.Handle("POST "+p+"/items/{id}/assign", auth(a.assignItem))

	mux.Handle("GET "+p+"/profiles", auth(a.listProfiles))
	mux.Handle("POST "+p+"/profiles", auth(a.createProfile))
	mux.Handle("PUT "+p+"/profiles/{id}", auth(a.updateProfile))
	mux.Handle("DELETE "+p+"/profiles/{id}", auth(a.deleteProfile))
	mux.Handle("PUT "+p+"/profiles/{id}/pin", auth(a.setPIN))
	mux.Handle("DELETE "+p+"/profiles/{id}/pin", auth(a.clearPIN))

	mux.Handle("GET "+p+"/devices", auth(a.listDevices))
	mux.Handle("POST "+p+"/devices/claim", auth(a.claimDevice))
	mux.Handle("DELETE "+p+"/devices/{id}", auth(a.deleteDevice))
	mux.Handle("GET "+p+"/devices/{id}/failures", auth(a.listFailures))
	mux.Handle("DELETE "+p+"/devices/{id}/failures", auth(a.clearFailures))

	mux.Handle("GET "+p+"/settings", auth(a.getSettings))
	mux.Handle("PUT "+p+"/settings", auth(a.putSettings))
	mux.Handle("POST "+p+"/hardware/test", auth(a.retestHardware))
	mux.Handle("GET "+p+"/status", auth(a.status))

	mux.HandleFunc(p+"/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "niet gevonden")
	})
	return a.checkHost(requireJSONForChanges(mux))
}

// allowedAdminHost: een IP-adres, een naam zonder punt (localhost, of een
// lokale hostnaam zoals "tower" van Unraid), een naam op .local, de host
// van het eigen adres, de Yomi Connect-naam of een naam uit AdminHosts.
// DNS-rebinding vereist een publieke naam van de aanvaller, en die heeft
// altijd een punt; zo'n onbekende naam betekent dat een site de browser van
// de gebruiker naar deze poort stuurt.
func (a *API) allowedAdminHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	switch {
	case host == "":
		return false
	case net.ParseIP(host) != nil, !strings.Contains(host, "."), strings.HasSuffix(host, ".local"):
		return true
	}
	if u, err := url.Parse(a.cfg.CustomURL); err == nil && a.cfg.CustomURL != "" && strings.EqualFold(u.Hostname(), host) {
		return true
	}
	if a.cfg.Connect != nil {
		if h := a.cfg.Connect.Hostname(); h != "" && strings.EqualFold(h, host) {
			return true
		}
	}
	return slices.ContainsFunc(a.cfg.AdminHosts, func(h string) bool { return strings.EqualFold(h, host) })
}

func (a *API) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.allowedAdminHost(r.Host) {
			writeError(w, http.StatusForbidden, "onbekend adres voor het beheerscherm; gebruik het IP-adres van de server")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requireJSONForChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		default:
			if !isJSON(r) {
				writeError(w, http.StatusUnsupportedMediaType, "verzoek moet Content-Type: application/json hebben")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(adminCookie)
		if err != nil || !a.admin.valid(c.Value, a.now()) {
			writeError(w, http.StatusUnauthorized, "niet aangemeld als beheerder")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) startAdminSession(w http.ResponseWriter) error {
	tok, err := a.admin.create(a.now())
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: adminCookie, Value: tok, Path: adminCookiePath,
		MaxAge: int(adminSessionTTL.Seconds()), Expires: a.now().Add(adminSessionTTL),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func (a *API) setupStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"needed": a.setting(r.Context(), passwordKey) == ""})
}

// setup maakt eenmalig het beheerderswachtwoord; daarna 409.
func (a *API) setup(w http.ResponseWriter, r *http.Request) {
	if !a.setupLimit.hit(remoteIP(r), setupLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, "te veel pogingen, probeer het over een minuut opnieuw")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	if n := utf8.RuneCountInString(body.Password); n < minPasswordLen || len(body.Password) > maxPasswordLen {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("wachtwoord moet minstens %d tekens hebben", minPasswordLen))
		return
	}
	if a.setting(r.Context(), passwordKey) != "" {
		writeError(w, http.StatusConflict, "de beheerder is al ingesteld")
		return
	}
	h, err := hashPassword(body.Password)
	if err != nil {
		a.internal(w, err)
		return
	}
	// Atomair: bij twee gelijktijdige setups wint er één.
	res, err := a.db.ExecContext(r.Context(),
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value WHERE settings.value = ''`,
		passwordKey, h)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeError(w, http.StatusConflict, "de beheerder is al ingesteld")
		return
	}
	if err := a.startAdminSession(w); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.loginLimit.hit(remoteIP(r), loginLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, "te veel pogingen, probeer het over een minuut opnieuw")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	stored := a.setting(r.Context(), passwordKey)
	if stored == "" {
		writeError(w, http.StatusConflict, "stel eerst een beheerderswachtwoord in")
		return
	}
	if len(body.Password) > maxPasswordLen || !checkPassword(stored, body.Password) {
		writeError(w, http.StatusUnauthorized, "onjuist wachtwoord")
		return
	}
	if err := a.startAdminSession(w); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(adminCookie); err == nil {
		a.admin.remove(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: "", Path: adminCookiePath, MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

// background voert f uit los van het verzoek; Wait wacht erop.
func (a *API) background(f func(ctx context.Context)) {
	ctx := a.cfg.Context
	if ctx == nil {
		ctx = context.Background()
	}
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		f(ctx)
	}()
}
