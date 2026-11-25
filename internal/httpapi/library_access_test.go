package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// hideLibrary takes the library away from every household directly in the
// database (the state to test the TV routes against).
func (e *env) hideLibrary(lib int64) {
	e.t.Helper()
	if _, err := e.db.Exec(`DELETE FROM household_libraries WHERE library_id = ?`, lib); err != nil {
		e.t.Fatal(err)
	}
}

// newLibrary creates a library through the admin API.
func (e *env) newLibrary(dir string, body map[string]any) int64 {
	e.t.Helper()
	body["kind"] = "movies"
	body["path"] = filepath.Join(e.media, dir)
	if err := os.MkdirAll(body["path"].(string), 0o755); err != nil {
		e.t.Fatal(err)
	}
	w := e.adminDo("POST", "/libraries", body)
	wantStatus(e.t, w, http.StatusCreated)
	return decodeBody[libraryResp](e.t, w).ID
}

// householdLibraries returns the library ids of a household.
func (e *env) householdLibraries(id int64) []int64 {
	e.t.Helper()
	w := e.adminDo("GET", "/households", nil)
	wantStatus(e.t, w, http.StatusOK)
	for _, h := range decodeBody[[]struct {
		ID         int64   `json:"id"`
		LibraryIDs []int64 `json:"libraryIds"`
	}](e.t, w) {
		if h.ID == id {
			return h.LibraryIDs
		}
	}
	e.t.Fatalf("household %d not listed", id)
	return nil
}

func TestPlayHiddenLibrary404(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	m, _ := e.movie("Hidden", probeH264, "")
	e.hideLibrary(e.lib)
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": m, "startSeconds": 0}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	if e.player.startCount() != 0 {
		t.Fatal("a title of a hidden library was started")
	}
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/items/"+itoa(m), nil, withBearer(sesTok)), http.StatusNotFound)
}

func TestSubtitlesHiddenLibrary404(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	m, _ := e.movie("Hidden", probeH264, "")
	p := e.play(sesTok, m, 0)
	e.hideLibrary(e.lib)
	wantStatus(t, e.do(e.tv, "GET", p.subURL(2), nil), http.StatusNotFound)
	if e.subCalls() != 0 {
		t.Fatal("subtitle of a hidden library was converted")
	}
}

func TestProgressHiddenLibrary404(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	m, _ := e.movie("Hidden", probeH264, "")
	e.hideLibrary(e.lib)
	w := e.do(e.tv, "PUT", "/api/v1/progress/"+itoa(m), map[string]any{"positionS": 1, "durationS": 10}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	w = e.do(e.tv, "PUT", "/api/v1/favorites/"+itoa(m), map[string]any{}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
}

func TestRemovingLibraryStopsPlay(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	m, _ := e.movie("Movie", probeH264, "")
	p := e.play(sesTok, m, 0)
	other := e.newLibrary("other", map[string]any{})

	// Taking away another library leaves the play alone.
	wantStatus(t, e.adminDo("PUT", "/households/1", map[string]any{"name": "Home", "libraryIds": []int64{e.lib}}), http.StatusOK)
	wantStatus(t, e.do(e.tv, "GET", p.PlaylistURL, nil), http.StatusOK)
	if len(e.player.stopped) != 0 {
		t.Fatalf("stopped = %v", e.player.stopped)
	}
	// Taking away its own library stops it.
	w := e.adminDo("PUT", "/households/1", map[string]any{"name": "Home", "libraryIds": []int64{other}})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[struct {
		LibraryIDs []int64 `json:"libraryIds"`
	}](t, w).LibraryIDs; !slices.Equal(got, []int64{other}) {
		t.Fatalf("libraryIds = %v", got)
	}
	if len(e.player.stopped) != 1 || e.player.stopped[0] != p.SessionID {
		t.Fatalf("stopped = %v, want [%s]", e.player.stopped, p.SessionID)
	}
	wantStatus(t, e.do(e.tv, "GET", p.PlaylistURL, nil), http.StatusNotFound)
}

func TestHouseholdLibraryIDsValidated(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("PUT", "/households/1", map[string]any{"name": "Home", "libraryIds": []int64{e.lib, 9999}})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "library_not_found")
	if got := e.householdLibraries(1); !slices.Equal(got, []int64{e.lib}) {
		t.Fatalf("a refused change was applied: %v", got)
	}
	w = e.adminDo("POST", "/households", map[string]any{"name": "New", "libraryIds": []int64{9999}})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "library_not_found")
	w = e.adminDo("POST", "/households", map[string]any{"name": "New", "libraryIds": []int64{}})
	wantStatus(t, w, http.StatusCreated)
	if got := decodeBody[householdResp2](t, w).LibraryIDs; len(got) != 0 {
		t.Fatalf("libraryIds = %v, want none", got)
	}
	// Absent: everything.
	if got := e.householdLibraries(e.household("All")); !slices.Equal(got, []int64{e.lib}) {
		t.Fatalf("default libraries = %v", got)
	}
}

type householdResp2 struct {
	LibraryIDs []int64 `json:"libraryIds"`
}

func TestNewLibraryDefaultsToAllHouseholds(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Second")
	lib := e.newLibrary("new", map[string]any{})
	for _, h := range []int64{1, h2} {
		if got := e.householdLibraries(h); !slices.Contains(got, lib) {
			t.Fatalf("household %d libraries = %v, want %d", h, got, lib)
		}
	}
}

func TestNewLibraryOnlyChosenHouseholds(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Second")
	lib := e.newLibrary("new", map[string]any{"householdIds": []int64{h2}})
	if got := e.householdLibraries(1); slices.Contains(got, lib) {
		t.Fatalf("household 1 libraries = %v, must not have %d", got, lib)
	}
	if got := e.householdLibraries(h2); !slices.Contains(got, lib) {
		t.Fatalf("household 2 libraries = %v, want %d", got, lib)
	}
	if err := os.MkdirAll(filepath.Join(e.media, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := e.adminDo("POST", "/libraries", map[string]any{"kind": "movies", "path": filepath.Join(e.media, "x"), "householdIds": []int64{9999}})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "household_not_found")
	if len(e.libraryRows()) != 2 {
		t.Fatalf("a refused library was created: %v", e.libraryRows())
	}
}

func (e *env) libraryRows() []int64 {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT id FROM libraries`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}
