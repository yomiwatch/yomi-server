package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/admins"
	"github.com/yomiwatch/yomi-server/internal/adminui"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

const (
	loginLimit     = 5                // attempts per IP per minute
	setupLimit     = 5                // attempts per IP per minute
	passwordLimit  = 5                // wrong current passwords per admin ...
	passwordWindow = 15 * time.Minute // ... within this window

	adminCookie     = "yomi_admin"
	adminCookiePath = "/admin"
	maxUserAgentLen = 256 // bytes of the User-Agent kept with a session
)

// AdminHandler returns the handler of the admin port: the admin API
// (/admin/api/v1/...) and the web UI (/admin/, see package adminui).
// Only its own session cookie gives access; device and session tokens of
// the TV (even of an admin profile) are never accepted. No CORS headers.
// Against CSRF: SameSite=Strict, and every changing request must have
// Content-Type: application/json (a form on another site cannot send that
// without a preflight). Against DNS rebinding: only known Host values (see
// allowedAdminHost). Only local client addresses are served (lanOnly, 403
// admin_lan_only); X-Forwarded-For counts only from a trusted proxy.
func (a *API) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	open := func(h http.HandlerFunc) http.Handler { return h }
	// auth: signed in, and no password change pending.
	auth := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(false, h) }
	// gated: signed in, also while the password must still be changed.
	gated := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(true, h) }
	const p = "/admin/api/v1"

	mux.Handle("GET "+p+"/session", open(a.session))
	mux.Handle("GET "+p+"/setup", open(a.setupStatus))
	mux.Handle("POST "+p+"/setup", open(a.setup))
	mux.Handle("POST "+p+"/login", open(a.login))
	mux.Handle("POST "+p+"/logout", gated(a.logout))

	mux.Handle("GET "+p+"/me", gated(a.getMe))
	mux.Handle("PUT "+p+"/me/password", gated(a.changeMyPassword))
	mux.Handle("GET "+p+"/me/sessions", auth(a.listMySessions))
	mux.Handle("DELETE "+p+"/me/sessions", auth(a.revokeMySessions))
	mux.Handle("DELETE "+p+"/me/sessions/{id}", auth(a.revokeMySession))

	mux.Handle("GET "+p+"/admins", auth(a.listAdmins))
	mux.Handle("POST "+p+"/admins", auth(a.createAdmin))
	mux.Handle("DELETE "+p+"/admins/{id}", auth(a.deleteAdmin))
	mux.Handle("POST "+p+"/admins/{id}/reset-password", auth(a.resetAdminPassword))

	mux.Handle("GET "+p+"/users", auth(a.listUsers))
	mux.Handle("PUT "+p+"/users/{id}", auth(a.updateUser))
	mux.Handle("DELETE "+p+"/users/{id}", auth(a.deleteUser))
	mux.Handle("POST "+p+"/users/{id}/password-link", auth(a.createPasswordLink))
	mux.Handle("DELETE "+p+"/users/{id}/sessions", auth(a.revokeUserSessions))
	mux.Handle("GET "+p+"/invitations", auth(a.listInvitations))
	mux.Handle("POST "+p+"/invitations", auth(a.createInvitation))
	mux.Handle("POST "+p+"/invitations/{id}/reissue", auth(a.reissueInvitation))
	mux.Handle("DELETE "+p+"/invitations/{id}", auth(a.revokeInvitation))

	mux.Handle("GET "+p+"/libraries", auth(a.listLibraries))
	mux.Handle("POST "+p+"/libraries", auth(a.createLibrary))
	mux.Handle("PUT "+p+"/libraries/{id}", auth(a.updateLibrary))
	mux.Handle("DELETE "+p+"/libraries/{id}", auth(a.deleteLibrary))
	mux.Handle("POST "+p+"/libraries/{id}/scan", auth(a.scanLibrary))
	mux.Handle("POST "+p+"/libraries/{id}/scan/stop", auth(a.stopScan))
	mux.Handle("GET "+p+"/folders", auth(a.browseFolders))
	mux.Handle("GET "+p+"/unmatched", auth(a.listUnmatched))
	mux.Handle("POST "+p+"/items/{id}/assign", auth(a.assignItem))
	mux.Handle("GET "+p+"/tmdb/search", auth(a.searchTMDB))
	mux.Handle("GET "+p+"/items", auth(a.listAdminItems))
	mux.Handle("GET "+p+"/items/{id}", auth(a.getAdminItem))
	mux.Handle("PUT "+p+"/items/{id}/rating", auth(a.setItemRating))
	// Open: static data the setup page offers before anyone is signed in.
	mux.Handle("GET "+p+"/rating-systems", open(a.listRatingSystems))

	mux.Handle("GET "+p+"/households", auth(a.listHouseholds))
	mux.Handle("POST "+p+"/households", auth(a.createHousehold))
	mux.Handle("PUT "+p+"/households/{id}", auth(a.updateHousehold))
	mux.Handle("DELETE "+p+"/households/{id}", auth(a.deleteHousehold))

	mux.Handle("GET "+p+"/profiles", auth(a.listProfiles))
	mux.Handle("POST "+p+"/profiles", auth(a.createProfile))
	mux.Handle("PUT "+p+"/profiles/{id}", auth(a.updateProfile))
	mux.Handle("DELETE "+p+"/profiles/{id}", auth(a.deleteProfile))
	mux.Handle("GET "+p+"/profiles/{id}/dependents", auth(a.profileDependentsHandler))
	mux.Handle("PUT "+p+"/profiles/{id}/pin", auth(a.setPIN))
	mux.Handle("DELETE "+p+"/profiles/{id}/pin", auth(a.clearPIN))

	mux.Handle("GET "+p+"/devices", auth(a.listDevices))
	mux.Handle("POST "+p+"/devices/claim", auth(a.claimDevice))
	mux.Handle("PUT "+p+"/devices/{id}", auth(a.updateDevice))
	mux.Handle("DELETE "+p+"/devices/{id}", auth(a.deleteDevice))
	mux.Handle("GET "+p+"/devices/{id}/failures", auth(a.listFailures))
	mux.Handle("DELETE "+p+"/devices/{id}/failures", auth(a.clearFailures))

	mux.Handle("GET "+p+"/settings", auth(a.getSettings))
	mux.Handle("PUT "+p+"/settings", auth(a.putSettings))
	mux.Handle("GET "+p+"/internet", auth(a.getInternet))
	mux.Handle("PUT "+p+"/internet", auth(a.putInternet))
	mux.Handle("POST "+p+"/internet/check", auth(a.checkInternet))
	mux.Handle("POST "+p+"/hardware/test", auth(a.retestHardware))
	mux.Handle("GET "+p+"/status", auth(a.status))
	mux.Handle("GET "+p+"/events", auth(a.listEvents))

	// Unknown API paths, also of other versions, answer JSON.
	apiNotFound := func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not found")
	}
	mux.HandleFunc("/admin/api/", apiNotFound)
	// Without it the mux would redirect /admin/api to /admin/api/.
	mux.HandleFunc("/admin/api", apiNotFound)

	// The web UI: public (the API behind it is protected), but behind the
	// Host check like everything on this port.
	mux.Handle(adminui.Prefix, adminui.Handler())
	toUI := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, adminui.Prefix, http.StatusPermanentRedirect)
	}
	mux.HandleFunc("GET /{$}", toUI)
	mux.HandleFunc("GET /admin", toUI)
	return a.logSlow(a.lanOnly(a.checkHost(requireJSONForChanges(mux))))
}

// allowedAdminHost: an IP address, a name without a dot (localhost, or a
// local hostname such as Unraid's "tower"), a name in .local, the host of
// the custom URL, the Yomi Connect name, its LAN name or a name from
// AdminHosts. DNS rebinding needs a public name of the attacker, and that
// always has a dot; such an unknown name means a site is sending the
// user's browser to this port.
func (a *API) allowedAdminHost(hostport string) bool { return a.knownHost(hostport) }

// knownHost is the Host check of both ports (allowedAdminHost,
// allowedTVHost).
func (a *API) knownHost(hostport string) bool {
	host := hostName(hostport)
	switch {
	case host == "":
		return false
	case net.ParseIP(host) != nil, !strings.Contains(host, "."), strings.HasSuffix(host, ".local"):
		return true
	}
	if cu := a.address().customURL; cu != "" {
		if u, err := url.Parse(cu); err == nil && strings.EqualFold(u.Hostname(), host) {
			return true
		}
	}
	if a.cfg.Connect != nil {
		for _, h := range []string{a.cfg.Connect.Hostname(), a.cfg.Connect.LANHostname()} {
			if h != "" && strings.EqualFold(h, host) {
				return true
			}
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
			if !auth.IsJSON(r) {
				writeError(w, http.StatusUnsupportedMediaType, apierr.CodeJSONRequired, "request must have Content-Type: application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// requireAdmin lets a request through only with a valid admin session
// cookie, and puts the admin and the session in the request context.
// While the admin must still change a temporary password only the routes
// made with duringPasswordChange are allowed; the others answer 403.
func (a *API) requireAdmin(duringPasswordChange bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(adminCookie)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, apierr.CodeAdminUnauthorized, "not signed in as administrator")
			return
		}
		// Not cancelled with the request: the lookup is short, and a
		// handler that keeps working after the client went away (the
		// hardware test) must still get through.
		ad, se, err := a.admins.SessionAdmin(context.WithoutCancel(r.Context()), c.Value)
		if errors.Is(err, admins.ErrNoSession) {
			writeError(w, http.StatusUnauthorized, apierr.CodeAdminUnauthorized, "not signed in as administrator")
			return
		}
		if err != nil {
			a.internal(w, err)
			return
		}
		if ad.MustChangePassword && !duringPasswordChange {
			writeError(w, http.StatusForbidden, apierr.CodePasswordChangeRequired, "change your temporary password first")
			return
		}
		ctx := withAdminContext(r.Context(), adminContext{admin: ad, session: se, token: c.Value})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// startAdminSession creates a session for ad and sets its cookie: with
// stay a cookie for 30 days, otherwise a browser-session cookie.
func (a *API) startAdminSession(w http.ResponseWriter, r *http.Request, ad admins.Admin, stay bool) error {
	tok, err := a.admins.NewSession(r.Context(), ad.ID, truncateUTF8(r.UserAgent(), maxUserAgentLen), stay)
	if err != nil {
		return err
	}
	c := &http.Cookie{
		Name: adminCookie, Value: tok, Path: adminCookiePath,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
	if stay {
		c.MaxAge = int(admins.StaySignedInTTL.Seconds())
		c.Expires = a.now().Add(admins.StaySignedInTTL)
	}
	http.SetCookie(w, c)
	return nil
}

func clearAdminCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: "", Path: adminCookiePath, MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// truncateUTF8 cuts s to at most n bytes without splitting a character.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func (a *API) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := a.admins.Count(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"setUp": n > 0, "onboardingDone": a.onboardingDone(r.Context())})
}

// session: GET /session is what the web UI needs at startup in one call:
// whether the server is set up, whether onboarding is finished, and the
// signed-in administrator (null without a valid session cookie).
func (a *API) session(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, err := a.admins.Count(ctx)
	if err != nil {
		a.internal(w, err)
		return
	}
	out := struct {
		SetUp              bool       `json:"setUp"`
		OnboardingDone     bool       `json:"onboardingDone"`
		Admin              *adminJSON `json:"admin"`
		MustChangePassword bool       `json:"mustChangePassword"`
	}{SetUp: n > 0, OnboardingDone: a.onboardingDone(ctx)}
	if c, err := r.Cookie(adminCookie); err == nil && c.Value != "" {
		ad, _, err := a.admins.SessionAdmin(context.WithoutCancel(ctx), c.Value)
		switch {
		case err == nil:
			j := toAdminJSON(ad)
			out.Admin, out.MustChangePassword = &j, ad.MustChangePassword
		case !errors.Is(err, admins.ErrNoSession):
			a.internal(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// setup creates the first administrator and the server name, once; after
// that 409. The new administrator is signed in (stay signed in).
func (a *API) setup(w http.ResponseWriter, r *http.Request) {
	if !a.setupLimit.hit(clientKey(a.adminClientIP(r)), setupLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts, try again in a minute")
		return
	}
	var body struct {
		ServerName string `json:"serverName"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		Language   string `json:"language"` // the admin UI's language; see setupLanguage
		// Optional; absent: derived from the language (see applySetupLanguage).
		MetadataLanguage *string `json:"metadataLanguage"`
		RatingCountry    *string `json:"ratingCountry"`
	}
	if !decode(w, r, &body) {
		return
	}
	// Checked before anything is created, so a refused setup can be sent again.
	var choice setupChoice
	if body.MetadataLanguage != nil {
		if !tmdb.ValidLanguage(*body.MetadataLanguage) {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidMetadataLanguage, "metadataLanguage must be a TMDB language like nl-NL or en-US")
			return
		}
		choice.metadataLanguage = *body.MetadataLanguage
	}
	if body.RatingCountry != nil {
		c := strings.ToUpper(strings.TrimSpace(*body.RatingCountry))
		if !tmdb.SupportedRatingCountry(c) {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidRatingCountry, "ratingCountry must be a country of GET /rating-systems")
			return
		}
		choice.ratingCountry = c
	}
	if n, err := a.admins.Count(r.Context()); err != nil {
		a.internal(w, err)
		return
	} else if n > 0 {
		writeError(w, http.StatusConflict, apierr.CodeAlreadySetUp, "the server has already been set up")
		return
	}
	name, ok := validServerName(body.ServerName)
	if !ok {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidServerName, "server name must have 1 to 64 characters")
		return
	}
	ad, err := a.admins.CreateFirst(r.Context(), body.Username, body.Password)
	if err != nil {
		a.adminError(w, err)
		return
	}
	// Only the setup that created the administrator sets the name.
	if err := a.setSetting(r.Context(), "server_name", name); err != nil {
		a.internal(w, err)
		return
	}
	if err := a.applySetupLanguage(r.Context(), setupLanguage(body.Language, r), choice); err != nil {
		a.internal(w, err)
		return
	}
	if err := a.startAdminSession(w, r, ad, true); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"admin": toAdminJSON(ad)})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	client := clientKey(a.adminClientIP(r))
	if !a.loginLimit.hit(client, loginLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts, try again in a minute")
		return
	}
	var body struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		StaySignedIn bool   `json:"staySignedIn"`
	}
	if !decode(w, r, &body) {
		return
	}
	if n, err := a.admins.Count(r.Context()); err != nil {
		a.internal(w, err)
		return
	} else if n == 0 {
		writeError(w, http.StatusConflict, apierr.CodeNotSetUp, "create the first administrator first")
		return
	}
	ad, err := a.admins.AuthenticateFrom(r.Context(), client, body.Username, body.Password)
	switch {
	case errors.Is(err, admins.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, apierr.CodeInvalidCredentials, "incorrect username or password")
		return
	case errors.Is(err, admins.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed sign-ins for this account, try again later")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	if err := a.startAdminSession(w, r, ad, body.StaySignedIn); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"admin": toAdminJSON(ad), "mustChangePassword": ad.MustChangePassword})
}

// logout ends this session and clears the cookie.
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.admins.RevokeToken(r.Context(), currentAdmin(r).token); err != nil {
		a.internal(w, err)
		return
	}
	clearAdminCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// bgContext is the context for background tasks.
func (a *API) bgContext() context.Context {
	if a.cfg.Context == nil {
		return context.Background()
	}
	return a.cfg.Context
}

// background runs f detached from the request; Wait waits for it.
func (a *API) background(f func(ctx context.Context)) {
	ctx := a.bgContext()
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		f(ctx)
	}()
}
