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

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

const (
	defaultPasswordIterations = 600000
	passwordSaltLen           = 16
	passwordKeyLen            = 32
	minPasswordLen            = 8
	maxPasswordLen            = 1024
	loginLimit                = 5 // attempts per IP per minute
	setupLimit                = 5 // attempts per IP per minute

	adminCookie     = "yomi_admin"
	adminCookiePath = "/admin"
	adminSessionTTL = 30 * 24 * time.Hour
	passwordKey     = "admin_password" // in settings
)

// passwordIterations is the number of PBKDF2 iterations; only tests lower it.
var passwordIterations = defaultPasswordIterations

// adminSessions keeps the admin sessions, by sha256 of the cookie.
type adminSessions struct {
	mu sync.Mutex
	m  map[string]time.Time // hash → expires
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

// hashPassword returns "pbkdf2-sha256$<iterations>$<salt>$<key>" (base64).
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

// AdminHandler returns the handler of the admin API (/admin/api/v1/...).
// Only its own session cookie gives access; device and session tokens of
// the TV (even of an admin profile) are never accepted. No CORS headers.
// Against CSRF: SameSite=Strict, and every changing request must have
// Content-Type: application/json (a form on another site cannot send that
// without a preflight). Against DNS rebinding: only known Host values (see
// allowedAdminHost). X-Forwarded-For never counts here; limits apply per
// connection address.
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
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not found")
	})
	return a.checkHost(requireJSONForChanges(mux))
}

// allowedAdminHost: an IP address, a name without a dot (localhost, or a
// local hostname such as Unraid's "tower"), a name in .local, the host of
// the custom URL, the Yomi Connect name or a name from AdminHosts. DNS
// rebinding needs a public name of the attacker, and that always has a
// dot; such an unknown name means a site is sending the user's browser to
// this port.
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
			writeError(w, http.StatusForbidden, apierr.CodeHostNotAllowed, "unknown address for the admin screen; use the server's IP address")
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
				writeError(w, http.StatusUnsupportedMediaType, apierr.CodeJSONRequired, "request must have Content-Type: application/json")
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
			writeError(w, http.StatusUnauthorized, apierr.CodeAdminUnauthorized, "not signed in as administrator")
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

// setup creates the administrator password once; after that 409.
func (a *API) setup(w http.ResponseWriter, r *http.Request) {
	if !a.setupLimit.hit(remoteIP(r), setupLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts, try again in a minute")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	if n := utf8.RuneCountInString(body.Password); n < minPasswordLen || len(body.Password) > maxPasswordLen {
		writeError(w, http.StatusBadRequest, apierr.CodePasswordTooShort, fmt.Sprintf("password must have at least %d characters", minPasswordLen))
		return
	}
	if a.setting(r.Context(), passwordKey) != "" {
		writeError(w, http.StatusConflict, apierr.CodeAlreadySetUp, "the administrator has already been set up")
		return
	}
	h, err := hashPassword(body.Password)
	if err != nil {
		a.internal(w, err)
		return
	}
	// Atomic: with two concurrent setups one wins.
	res, err := a.db.ExecContext(r.Context(),
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value WHERE settings.value = ''`,
		passwordKey, h)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeError(w, http.StatusConflict, apierr.CodeAlreadySetUp, "the administrator has already been set up")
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
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts, try again in a minute")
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
		writeError(w, http.StatusConflict, apierr.CodeNotSetUp, "set an administrator password first")
		return
	}
	if len(body.Password) > maxPasswordLen || !checkPassword(stored, body.Password) {
		writeError(w, http.StatusUnauthorized, apierr.CodeWrongPassword, "incorrect password")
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

// background runs f detached from the request; Wait waits for it.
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
