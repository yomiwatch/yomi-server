package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func do(t *testing.T, h http.Handler, token string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "/x", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func expect401(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%s: status %d", what, w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["fout"] == "" {
		t.Fatalf("%s: body %q", what, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("%s: content-type %q", what, ct)
	}
}

func TestRequireDevice(t *testing.T) {
	s, d, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	sess, _ := s.SelectProfile(t.Context(), dev, addProfile(t, d, "A"), "")
	h := s.RequireDevice(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dv, ok := DeviceFromContext(r.Context())
		if !ok {
			t.Error("geen apparaat in context")
		}
		fmt.Fprint(w, dv.ID, dv.Name)
	}))
	if w := do(t, h, tok); w.Code != 200 || w.Body.String() != fmt.Sprint(dev, "tv") {
		t.Fatalf("geldig token: %d %q", w.Code, w.Body.String())
	}
	expect401(t, do(t, h, ""), "geen token")
	expect401(t, do(t, h, "yd_onzin"), "onbekend token")
	expect401(t, do(t, h, sess), "sessietoken als apparaattoken")
}

func TestRequireSession(t *testing.T) {
	s, d, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	sess, _ := s.SelectProfile(t.Context(), dev, p, "")
	h := s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dv, ok1 := DeviceFromContext(r.Context())
		pr, ok2 := ProfileFromContext(r.Context())
		if !ok1 || !ok2 {
			t.Error("apparaat of profiel ontbreekt")
		}
		fmt.Fprint(w, dv.ID, pr.ID, pr.Name)
	}))
	if w := do(t, h, sess); w.Code != 200 || w.Body.String() != fmt.Sprint(dev, p, "A") {
		t.Fatalf("geldige sessie: %d %q", w.Code, w.Body.String())
	}
	expect401(t, do(t, h, tok), "apparaattoken als sessietoken")
	expect401(t, do(t, h, "ys_onzin"), "onbekende sessie")
	r := httptest.NewRequest("GET", "/x", nil)
	r.Header.Set("Authorization", "Basic "+sess)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	expect401(t, w, "geen Bearer")
}

// Een sessietoken van profiel A geeft geen toegang tot de voortgang van B:
// het profiel komt uitsluitend uit het token, niet uit het verzoek.
func TestSessionOfAOnlySeesProgressOfA(t *testing.T) {
	s, d, _ := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	a := addProfile(t, d, "A")
	b := addProfile(t, d, "B")
	s.SetPIN(t.Context(), b, "9999")
	stmts := []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'films','/m')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'film',1,'F')`,
	}
	for _, q := range stmts {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	d.Exec(`INSERT INTO progress(profile_id,item_id,position_s) VALUES(?,1,11)`, a)
	d.Exec(`INSERT INTO progress(profile_id,item_id,position_s) VALUES(?,1,22)`, b)
	sessA, err := s.SelectProfile(t.Context(), dev, a, "")
	if err != nil {
		t.Fatal(err)
	}
	h := s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pr, _ := ProfileFromContext(r.Context())
		var pos float64
		d.QueryRow(`SELECT position_s FROM progress WHERE profile_id=? AND item_id=1`, pr.ID).Scan(&pos)
		fmt.Fprint(w, pos)
	}))
	r := httptest.NewRequest("GET", fmt.Sprintf("/x?profileId=%d", b), nil)
	r.Header.Set("Authorization", "Bearer "+sessA)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "11" {
		t.Fatalf("sessie A ziet %q (status %d), verwacht voortgang van A", w.Body.String(), w.Code)
	}
	// Sessie voor B is zonder pincode niet te krijgen.
	if _, err := s.SelectProfile(t.Context(), dev, b, ""); err == nil {
		t.Fatal("profiel B zonder pincode geselecteerd")
	}
}

func TestAuthenticateTokenDeviceToken(t *testing.T) {
	s, _, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	id, err := s.AuthenticateToken(t.Context(), tok)
	if err != nil || id.DeviceID != dev || id.ProfileID != 0 {
		t.Fatalf("%+v %v", id, err)
	}
	for _, bad := range []string{"", "yd_", "ys_", "xx_abc", tok + "x"} {
		if _, err := s.AuthenticateToken(t.Context(), bad); err == nil {
			t.Errorf("token %q geaccepteerd", bad)
		}
	}
}
