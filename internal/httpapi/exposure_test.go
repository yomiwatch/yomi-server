package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
)

func TestConfirmPasswordLockoutEndsSession(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	for i := range 10 {
		w := e.confirmPassword(c, "wrong-password")
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeInvalidCredentials)
		if i%5 == 4 {
			e.clock.add(time.Minute) // past the 5 per minute limit
		}
	}
	w := e.confirmPassword(c, userPassword)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
	cleared := false
	for _, k := range w.Result().Cookies() {
		if k.Name == c.Name && k.Value == "" && k.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("cookie not cleared: %v", w.Header().Values("Set-Cookie"))
	}
	w = e.webDo("GET", "/me", nil, withCookie(c))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
}

func TestChangePasswordLockoutEndsSession(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	for i := range 10 {
		wantStatus(t, e.confirmPassword(c, "wrong-password"), http.StatusUnauthorized)
		if i%5 == 4 {
			e.clock.add(time.Minute)
		}
	}
	w := e.webDo("PUT", "/me/password",
		map[string]string{"currentPassword": userPassword, "newPassword": "another-password"}, withCookie(c))
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
}

func TestDeviceRequestLimitedPer64(t *testing.T) {
	e := newEnv(t)
	e.internetOn(8098) // public clients reach the TV port
	for i := 1; i <= 5; i++ {
		wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{},
			withRemote("[2001:db8::"+itoa(int64(i))+"]:1"), withTLS), http.StatusOK)
	}
	w := e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("[2001:db8::6]:1"), withTLS)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
	// Another /64 is not limited.
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("[2001:db8:0:1::1]:1"), withTLS), http.StatusOK)
}

func TestExchangeLimitedPer64(t *testing.T) {
	e := newEnv(t)
	e.internetOn(8098) // public clients reach the TV port
	bad := map[string]string{"code": "AAAAAA"}
	for i := 1; i <= 10; i++ {
		wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/exchange", bad,
			withRemote("[2001:db8::"+itoa(int64(i))+"]:1"), withTLS), http.StatusBadRequest)
	}
	w := e.do(e.h, "POST", "/api/v1/devices/exchange", bad, withRemote("[2001:db8::11]:1"), withTLS)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
}

func TestTokenLookupLimited(t *testing.T) {
	for _, path := range []string{"/invitations/x", "/password-links/x"} {
		e := newEnv(t)
		from := withRemote("10.9.9.9:1")
		for i := range 30 {
			if w := e.webDo("GET", path, nil, from); w.Code != http.StatusGone {
				t.Fatalf("%s attempt %d: %d %s", path, i+1, w.Code, w.Body)
			}
		}
		w := e.webDo("GET", path, nil, from)
		wantStatus(t, w, http.StatusTooManyRequests)
		wantError(t, w, apierr.CodeRateLimited)
		// Another address still gets an answer.
		wantStatus(t, e.webDo("GET", path, nil, withRemote("10.9.9.10:1")), http.StatusGone)
	}
}

func TestLoginSameAnswerForUnknownUser(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	unknown := e.webLogin("ghost", "wrong-password", false)
	wrong := e.webLogin("anna", "wrong-password", false)
	wantStatus(t, unknown, http.StatusUnauthorized)
	wantStatus(t, wrong, http.StatusUnauthorized)
	if a, b := wantError(t, unknown, apierr.CodeInvalidCredentials), wantError(t, wrong, apierr.CodeInvalidCredentials); a != b {
		t.Fatalf("messages differ: %q vs %q", a, b)
	}
	if strings.TrimSpace(unknown.Body.String()) != strings.TrimSpace(wrong.Body.String()) {
		t.Fatalf("bodies differ: %s vs %s", unknown.Body, wrong.Body)
	}
}

// Over TLS only the __Host- cookie counts.
func TestOnlyHostPrefixedCookieCountsOverTLS(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	w := e.webLogin("anna", userPassword, false, withTLS)
	wantStatus(t, w, http.StatusOK)
	c := userCookieFrom(t, w)
	w = e.webDo("GET", "/me", nil, withTLS, withCookie(&http.Cookie{Name: auth.PlainUserCookie, Value: c.Value}))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, withTLS, withCookie(c)), http.StatusOK)
}
