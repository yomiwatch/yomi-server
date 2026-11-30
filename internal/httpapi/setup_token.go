package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"path"

	"github.com/yomiwatch/yomi-server/internal/adminui"
	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// The one-time setup token of VPS mode. On a VPS nothing is "local" but
// loopback, so the first administrator cannot be created from the home
// network as at home. While no administrator exists the server holds a
// random token, in memory only and new at every start; the log shows it
// as the setup link (https://<name>/admin/?setup=<token>). From outside,
// over https, the token opens the setup page and nothing else
// (setupAllowedPath). It travels as the header X-Yomi-Setup or the cookie
// yomi_setup, which the link sets. A wrong token answers like a missing
// one (403 admin_lan_only). A wrong header or link costs a hit of
// setupLimit, the limit of POST /setup; a wrong cookie (from an earlier
// start) is deleted instead. A successful setup ends the token.

const (
	setupTokenHeader = "X-Yomi-Setup"
	setupTokenCookie = "yomi_setup"
	setupTokenParam  = "setup"
)

// initSetupToken makes the setup token in VPS mode while no administrator
// exists. When the administrators cannot be counted it still makes one:
// that fails closed (the admin screen stays shut from outside until an
// administrator exists, see adminFromOutsideAllowed), and POST /setup
// checks again for itself.
func (a *API) initSetupToken(ctx context.Context) {
	if !a.cfg.VPS {
		return
	}
	n, err := a.users.CountAdmins(ctx)
	if err != nil {
		a.log.Warn("counting administrators for the setup token failed", "err", err)
	} else if n > 0 {
		return
	}
	b := make([]byte, 32)
	rand.Read(b) // never fails (crypto/rand)
	tok := base64.RawURLEncoding.EncodeToString(b)
	a.setupToken.Store(&tok)
}

// SetupToken returns the setup token for the setup link, "" when there is
// none: outside VPS mode, or once an administrator exists.
func (a *API) SetupToken() string {
	if p := a.setupToken.Load(); p != nil {
		return *p
	}
	return ""
}

// setupPending reports whether VPS mode still waits for its first
// administrator (the setup token exists).
func (a *API) setupPending() bool { return a.setupToken.Load() != nil }

// endSetupToken ends the setup token (after setup) and deletes the cookie
// in the browser of w.
func (a *API) endSetupToken(w http.ResponseWriter) {
	if !a.cfg.VPS {
		return
	}
	a.setupToken.Store(nil)
	http.SetCookie(w, setupCookie("", -1))
}

// setupCookie is the yomi_setup cookie: for the admin screen only, never
// readable by script, https only and never sent from another site.
// maxAge -1 deletes it; 0 makes it last for the browser session.
func setupCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: setupTokenCookie, Value: value, Path: "/admin", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
}

// validSetupToken reports whether tok is the current setup token
// (compared in constant time).
func (a *API) validSetupToken(tok string) bool {
	cur := a.setupToken.Load()
	return cur != nil && tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(*cur)) == 1
}

// setupAllowedPath reports whether the setup token may open r: the admin
// screen's files (GET or HEAD under /admin, not under /admin/api) and
// GET /session, GET /setup, POST /setup and GET /rating-systems of the
// admin API. A path with escapes that decoding changes (RawPath set, such
// as %2F) is never allowed: the mux does not split segments at an
// encoded slash, so x%2F..%2F..%2Fsetup would clean to an allowed path
// here but be routed to another handler.
func setupAllowedPath(r *http.Request) bool {
	if r.URL.RawPath != "" {
		return false
	}
	p := path.Clean("/" + r.URL.Path)
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	const api = "/admin/api/v1"
	switch {
	case !under(p, "/admin/api"):
		return get
	case p == api+"/session", p == api+"/rating-systems":
		return r.Method == http.MethodGet
	case p == api+"/setup":
		return r.Method == http.MethodGet || r.Method == http.MethodPost
	}
	return false
}

// setupTokenOpens reports whether r may pass the admin gate from outside
// on its setup token (VPS mode before setup, over https or through the
// custom URL's proxy, on a setupAllowedPath). The header is checked
// first: a wrong one costs a setupLimit hit, and once over the limit even
// the right one answers 429 rate_limited, written here (handled true).
// Without the header the cookie counts; a wrong cookie is deleted.
func (a *API) setupTokenOpens(w http.ResponseWriter, r *http.Request) (pass, handled bool) {
	if !a.cfg.VPS || !a.setupPending() || (r.TLS == nil && !a.customHost(r)) || !setupAllowedPath(r) {
		return false, false
	}
	if tok := r.Header.Get(setupTokenHeader); tok != "" {
		return a.checkSetupToken(w, r, tok)
	}
	c, err := r.Cookie(setupTokenCookie)
	if err != nil || c.Value == "" {
		return false, false
	}
	if a.validSetupToken(c.Value) {
		return true, false
	}
	// A wrong cookie is almost always that of an earlier start (the token
	// is new at every start): it is deleted and costs no setupLimit hit,
	// or the page and its files would use up the limit and lock the owner
	// out of the new link. Guessing through it is no use: 32 random bytes.
	http.SetCookie(w, setupCookie("", -1))
	return false, false
}

// checkSetupToken counts tok against setupLimit (a right one is refunded)
// and reports whether it is the setup token; over the limit it writes
// 429 rate_limited (handled true).
func (a *API) checkSetupToken(w http.ResponseWriter, r *http.Request, tok string) (ok, handled bool) {
	key, now := clientKey(a.adminClientIP(r)), a.now()
	if !a.setupLimit.hit(key, setupLimit, now) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts, try again in a minute")
		return false, true
	}
	if !a.validSetupToken(tok) {
		return false, false
	}
	a.setupLimit.refund(key, now)
	return true, false
}

// setupLink answers the setup link (?setup=<token> on the admin screen in
// VPS mode, not on its API). With the right token it sets the cookie and
// answers a small page that moves on to the admin screen without the token
// in the address (setupLinkPage); with a wrong one, 403 admin_lan_only (and
// a setupLimit hit). Once the token is gone (setup is done) the link only
// redirects to the admin screen: it is the one address the owner ever saw,
// and it grants nothing. It reports whether r was such a link.
func (a *API) setupLink(w http.ResponseWriter, r *http.Request) bool {
	if !a.cfg.VPS || under(r.URL.Path, "/admin/api") || !r.URL.Query().Has(setupTokenParam) {
		return false
	}
	if !a.setupPending() {
		http.Redirect(w, r, adminui.Prefix, http.StatusSeeOther)
		return true
	}
	ok, handled := a.checkSetupToken(w, r, r.URL.Query().Get(setupTokenParam))
	switch {
	case handled:
	case ok:
		http.SetCookie(w, setupCookie(r.URL.Query().Get(setupTokenParam), 0))
		writeSetupLinkPage(w)
	default:
		writeAdminLANOnly(w)
	}
	return true
}

// setupLinkPage moves on to the admin screen. It is a page, not a
// redirect: after a click on the link in another site (a provider's web
// console, webmail, chat) a redirect is still part of that cross-site
// navigation, so the browser would not send the SameSite=Strict cookie
// with it. A navigation that this same-origin page starts is same-site.
// A meta refresh needs no script (the CSP allows none); the link is for
// a browser that does not follow it.
const setupLinkPage = `<!doctype html>
<html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="0;url=/admin/">
<title>Yomi</title></head>
<body><p><a href="/admin/">Continue to the admin screen</a></p></body></html>
`

// writeSetupLinkPage writes setupLinkPage: never cached, and without a
// Referer (the address it came from holds the token).
func writeSetupLinkPage(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(setupLinkPage))
}

// writeAdminLANOnly writes 403 admin_lan_only (adminGate).
func writeAdminLANOnly(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, apierr.CodeAdminLANOnly, "the admin screen is only available from the home network")
}
