package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/adminui"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/compat"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
	"github.com/yomiwatch/yomi-server/internal/users"
)

const (
	setupLimit    = 5 // attempts per IP per minute
	passwordLimit = 5 // wrong current passwords per user per minute (web_account.go)

	maxUserAgentLen = 256 // bytes of the User-Agent kept with a session
)

// adminHandler serves the admin API (/admin/api/v1/...) and the web UI
// (/admin/, see package adminui). Only the user cookie of a server
// administrator gives access (requireAdmin); device and session tokens of
// the TV are never accepted. No CORS headers. Against CSRF: SameSite=Strict,
// the Origin check (originCheck) and every changing request must have
// Content-Type: application/json (a form on another site cannot send that
// without a preflight). Handler puts the Host check (DNS rebinding) and
// the admin gate (only from the home network) in front of it.
func (a *API) adminHandler() http.Handler {
	mux := http.NewServeMux()
	open := func(h http.HandlerFunc) http.Handler { return h }
	auth := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	// change: a change to accounts, access, TVs or settings. With the
	// setting adminConfirmPassword on, it needs a password confirmed in
	// the last 10 minutes (requireAdminConfirmed).
	change := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(a.requireAdminConfirmed(h)) }
	const p = "/admin/api/v1"

	mux.Handle("GET "+p+"/session", open(a.session))
	mux.Handle("GET "+p+"/setup", open(a.setupStatus))
	mux.Handle("POST "+p+"/setup", open(a.setup))
	mux.Handle("POST "+p+"/confirm-password", auth(a.webConfirmPassword))

	mux.Handle("GET "+p+"/users", auth(a.listUsers))
	mux.Handle("PUT "+p+"/users/{id}", change(a.updateUser))
	mux.Handle("PUT "+p+"/users/{id}/admin", change(a.setUserAdmin))
	mux.Handle("DELETE "+p+"/users/{id}", change(a.deleteUser))
	mux.Handle("POST "+p+"/users/{id}/password-link", change(a.createPasswordLink))
	mux.Handle("DELETE "+p+"/users/{id}/sessions", change(a.revokeUserSessions))
	mux.Handle("GET "+p+"/invitations", auth(a.listInvitations))
	mux.Handle("POST "+p+"/invitations", change(a.createInvitation))
	mux.Handle("POST "+p+"/invitations/{id}/reissue", change(a.reissueInvitation))
	mux.Handle("DELETE "+p+"/invitations/{id}", change(a.revokeInvitation))

	mux.Handle("GET "+p+"/libraries", auth(a.listLibraries))
	mux.Handle("POST "+p+"/libraries", auth(a.createLibrary))
	mux.Handle("PUT "+p+"/libraries/{id}", auth(a.updateLibrary))
	mux.Handle("DELETE "+p+"/libraries/{id}", auth(a.deleteLibrary))
	mux.Handle("POST "+p+"/libraries/{id}/scan", auth(a.scanLibrary))
	mux.Handle("POST "+p+"/libraries/{id}/scan/stop", auth(a.stopScan))
	mux.Handle("GET "+p+"/folders", auth(a.browseFolders))
	mux.Handle("POST "+p+"/items/{id}/assign", auth(a.assignItem))
	mux.Handle("POST "+p+"/items/{id}/scan", auth(a.scanItem))
	mux.Handle("PUT "+p+"/episodes/{id}/number", auth(a.setEpisodeNumber))
	mux.Handle("DELETE "+p+"/episodes/{id}/number", auth(a.clearEpisodeNumber))
	mux.Handle("GET "+p+"/tmdb/search", auth(a.searchTMDB))
	mux.Handle("GET "+p+"/tmdb/posters/{file}", auth(a.tmdbPoster))
	mux.Handle("GET "+p+"/items", auth(a.listAdminItems))
	mux.Handle("GET "+p+"/items/{id}", auth(a.getAdminItem))
	mux.Handle("PUT "+p+"/items/{id}/rating", auth(a.setItemRating))
	mux.Handle("PUT "+p+"/items/{id}/kids", auth(a.setItemKids))
	// Open: static data the setup page offers before anyone is signed in.
	mux.Handle("GET "+p+"/rating-systems", open(a.listRatingSystems))

	mux.Handle("GET "+p+"/households", auth(a.listHouseholds))
	mux.Handle("POST "+p+"/households", change(a.createHousehold))
	mux.Handle("PUT "+p+"/households/{id}", change(a.updateHousehold))
	mux.Handle("DELETE "+p+"/households/{id}", change(a.deleteHousehold))

	mux.Handle("GET "+p+"/profiles", auth(a.listProfiles))
	mux.Handle("POST "+p+"/profiles", change(a.createProfile))
	mux.Handle("PUT "+p+"/profiles/{id}", change(a.updateProfile))
	mux.Handle("DELETE "+p+"/profiles/{id}", change(a.deleteProfile))
	mux.Handle("GET "+p+"/profiles/{id}/dependents", auth(a.profileDependentsHandler))
	mux.Handle("PUT "+p+"/profiles/{id}/pin", change(a.setPIN))
	mux.Handle("DELETE "+p+"/profiles/{id}/pin", change(a.clearPIN))

	mux.Handle("GET "+p+"/devices", auth(a.listDevices))
	mux.Handle("POST "+p+"/devices/claim", change(a.claimDevice))
	mux.Handle("PUT "+p+"/devices/{id}", change(a.updateDevice))
	mux.Handle("DELETE "+p+"/devices/{id}", change(a.deleteDevice))
	mux.Handle("GET "+p+"/devices/{id}/failures", auth(a.listFailures))
	mux.Handle("DELETE "+p+"/devices/{id}/failures", auth(a.clearFailures))

	mux.Handle("GET "+p+"/settings", auth(a.getSettings))
	mux.Handle("PUT "+p+"/settings", change(a.putSettings))
	mux.Handle("GET "+p+"/subtitles/providers", auth(a.getSubtitleProviders))
	mux.Handle("PUT "+p+"/subtitles/providers", change(a.putSubtitleProviders))
	mux.Handle("GET "+p+"/providers", auth(a.getProviders))
	mux.Handle("POST "+p+"/providers/{id}", change(a.addProvider))
	mux.Handle("DELETE "+p+"/providers/{id}", change(a.removeProvider))
	mux.Handle("PUT "+p+"/providers/{id}", change(a.putProvider))
	mux.Handle("POST "+p+"/providers/{id}/test", auth(a.testProvider))
	mux.Handle("GET "+p+"/subtitles/status", auth(a.subtitleStatus))
	mux.Handle("GET "+p+"/segments/sources", auth(a.getSegmentSources))
	mux.Handle("PUT "+p+"/segments/sources", change(a.putSegmentSources))
	mux.Handle("GET "+p+"/segments/status", auth(a.segmentStatus))
	mux.Handle("POST "+p+"/items/{id}/subtitles/search", auth(a.searchSubtitles))
	mux.Handle("POST "+p+"/items/{id}/subtitles/sync", auth(a.syncSubtitles))
	mux.Handle("POST "+p+"/subtitles/{id}/reject", auth(a.rejectSubtitle))
	mux.Handle("GET "+p+"/internet", auth(a.getInternet))
	mux.Handle("PUT "+p+"/internet", change(a.putInternet))
	mux.Handle("PUT "+p+"/internet/admin", change(a.putInternetAdmin))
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
	// gates like everything on the port.
	mux.Handle(adminui.Prefix, adminui.Handler())
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, adminui.Prefix, http.StatusPermanentRedirect)
	})
	return a.logSlow(requireJSONForChanges(mux))
}

// knownHost is the Host check (hostCheck): an IP address, a name without
// a dot (localhost, or a local hostname such as Unraid's "tower"), a name
// in .local, the host of the custom URL, the Yomi Connect name, its LAN
// name or a name from AdminHosts. DNS rebinding needs a public name of
// the attacker, and that always has a dot; such an unknown name means a
// site is sending the user's browser to this port.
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

// requireAdmin lets a request through only with the user cookie of a
// server administrator (the same lookup as cookieUser) and puts the user
// in the request context (currentUser). Without a valid session 401
// admin_unauthorized; while the temporary password must still be changed
// 403 password_change_required; without the administrator right 403
// admin_required.
func (a *API) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Not cancelled with the request: the lookup is short, and a
		// handler that keeps working after the client went away (the
		// hardware test) must still get through.
		wu, ok, err := a.cookieUser(r.WithContext(context.WithoutCancel(r.Context())))
		switch {
		case err != nil:
			a.internal(w, err)
			return
		case !ok:
			writeError(w, http.StatusUnauthorized, apierr.CodeAdminUnauthorized, "not signed in")
			return
		case wu.user.MustChangePassword:
			writePasswordChangeRequired(w)
			return
		case !wu.user.IsAdmin:
			writeError(w, http.StatusForbidden, apierr.CodeAdminRequired, "only a server administrator can do this")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), webUserKey{}, wu)))
	})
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
	n, err := a.users.CountAdmins(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"setUp": n > 0, "onboardingDone": a.onboardingDone(r.Context()), "apiLevel": compat.APILevel})
}

// sessionUserJSON is the signed-in user of GET /session and POST /setup.
type sessionUserJSON struct {
	ID                 int64  `json:"id"`
	Username           string `json:"username"`
	IsAdmin            bool   `json:"isAdmin"`
	MustChangePassword bool   `json:"mustChangePassword"`
}

func toSessionUserJSON(u users.User) sessionUserJSON {
	return sessionUserJSON{ID: u.ID, Username: u.Username, IsAdmin: u.IsAdmin, MustChangePassword: u.MustChangePassword}
}

// session: GET /session is what the web UI needs at startup in one call:
// whether the server is set up (a server administrator exists), whether
// onboarding is finished, and the signed-in user (null without a valid
// user cookie; also a user without the administrator right, or one who
// must still change the password, so the UI can say so).
func (a *API) session(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, err := a.users.CountAdmins(ctx)
	if err != nil {
		a.internal(w, err)
		return
	}
	out := struct {
		SetUp          bool             `json:"setUp"`
		OnboardingDone bool             `json:"onboardingDone"`
		User           *sessionUserJSON `json:"user"`
	}{SetUp: n > 0, OnboardingDone: a.onboardingDone(ctx)}
	wu, ok, err := a.cookieUser(r.WithContext(context.WithoutCancel(ctx)))
	if err != nil {
		a.internal(w, err)
		return
	}
	if ok {
		j := toSessionUserJSON(wu.user)
		out.User = &j
	}
	writeJSON(w, http.StatusOK, out)
}

// setup creates the first server administrator (a whole-household user of
// household 1) with a profile of the same name, and the server name, once; after that 409 already_set_up.
// The new user is signed in (stay signed in), with a browser device in
// that household.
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
	if n, err := a.users.CountAdmins(r.Context()); err != nil {
		a.internal(w, err)
		return
	} else if n > 0 {
		a.endSetupToken(w)
		writeAlreadySetUp(w)
		return
	}
	// Absent or empty: the default name (changed later in the settings).
	if body.ServerName == "" {
		body.ServerName = defaultServerName
	}
	name, ok := validServerName(body.ServerName)
	if !ok {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidServerName, "server name must have 1 to 64 characters")
		return
	}
	// Household 1, the default one; on a server upgraded from
	// administrator accounts that deleted it, the oldest household.
	var household int64
	if err := a.db.QueryRowContext(r.Context(),
		`SELECT id FROM households ORDER BY id = 1 DESC, id LIMIT 1`).Scan(&household); err != nil {
		a.internal(w, err)
		return
	}
	// With a profile named as the administrator typed their username (users
	// have no display name); a valid username has at most 32 characters,
	// within the profile name limit.
	profile := users.FirstProfile{Name: strings.TrimSpace(body.Username), Color: defaultColor}
	u, err := a.users.CreateFirstAdmin(r.Context(), body.Username, body.Password, household, profile)
	if errors.Is(err, users.ErrAlreadySetUp) {
		a.endSetupToken(w)
		writeAlreadySetUp(w)
		return
	}
	if err != nil {
		a.webAccountError(w, err)
		return
	}
	// The administrator exists: the setup token has done its work.
	a.endSetupToken(w)
	// Only the setup that created the administrator sets the name.
	if err := a.setSetting(r.Context(), "server_name", name); err != nil {
		a.internal(w, err)
		return
	}
	if err := a.applySetupLanguage(r.Context(), setupLanguage(body.Language, r), choice); err != nil {
		a.internal(w, err)
		return
	}
	if _, err := a.startUserSession(w, r, u, users.WebStaySignedIn, ""); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": toSessionUserJSON(u)})
}

func writeAlreadySetUp(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, apierr.CodeAlreadySetUp, "the server has already been set up")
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
