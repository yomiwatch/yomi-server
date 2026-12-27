package httpapi

import (
	"net/http"
	"reflect"
	"testing"
)

func TestDeleteContinue(t *testing.T) {
	e := newEnv(t)
	_, ses, _ := e.tvSession()
	m, _ := e.movie("Alpha", probeH264, "")
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/progress/"+itoa(m), map[string]float64{"positionS": 1200, "durationS": 6000}, withBearer(ses)), http.StatusNoContent)
	home := func() []map[string]any {
		w := e.do(e.h, "GET", "/api/v1/home", nil, withBearer(ses))
		wantStatus(t, w, 200)
		return decodeBody[struct {
			V []map[string]any `json:"continueWatching"`
		}](t, w).V
	}
	if v := home(); len(v) != 1 {
		t.Fatalf("continueWatching before = %v", v)
	}
	path := "/api/v1/continue/" + itoa(m)
	wantStatus(t, e.do(e.h, "DELETE", path, nil, withBearer(ses)), http.StatusNoContent)
	if v := home(); len(v) != 0 {
		t.Fatalf("continueWatching after delete = %v", v)
	}
	wantStatus(t, e.do(e.h, "DELETE", path, nil, withBearer(ses)), http.StatusNoContent)
	wantError(t, e.do(e.h, "DELETE", "/api/v1/continue/99999", nil, withBearer(ses)), "item_not_found")
	wantStatus(t, e.do(e.h, "DELETE", path, nil), http.StatusUnauthorized)
}

func TestServerInfoFeatures(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(e.pair("TV")))
	wantStatus(t, w, 200)
	body := decodeBody[struct {
		Features []string `json:"features"`
	}](t, w)
	if want := []string{"continueRemove"}; !reflect.DeepEqual(body.Features, want) {
		t.Fatalf("features = %v, want %v", body.Features, want)
	}
}
