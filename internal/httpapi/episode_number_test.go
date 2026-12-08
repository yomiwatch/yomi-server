package httpapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/scan"
)

func TestSetEpisodeNumber(t *testing.T) {
	e := newEnv(t)
	series, _, ep := e.series("Hawkeye")
	e.scanner.renumber = func(context.Context, int64) (int64, int64, error) { return series, 77, nil }
	w := e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", map[string]int{"season": 1, "episode": 5})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]int64](t, w); got["seriesId"] != series || got["episodeId"] != 77 {
		t.Fatalf("body = %v", got)
	}
	e.api.Wait()
	if len(e.scanner.renumbered) != 1 || e.scanner.renumbered[0] != [3]int64{ep, 1, 5} {
		t.Fatalf("calls %v", e.scanner.renumbered)
	}
	if e.matcher.enriched != 1 {
		t.Errorf("enriched %d times, want 1", e.matcher.enriched)
	}

	w = e.adminDo("DELETE", "/episodes/"+itoa(ep)+"/number", nil)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]int64](t, w); got["seriesId"] != series || got["episodeId"] != 77 {
		t.Fatalf("body = %v", got)
	}
	e.api.Wait()
	if len(e.scanner.renumbered) != 2 || e.scanner.renumbered[1] != [3]int64{ep, -1, -1} {
		t.Fatalf("calls %v", e.scanner.renumbered)
	}
}

func TestSetEpisodeNumberInvalid(t *testing.T) {
	e := newEnv(t)
	_, _, ep := e.series("Hawkeye")
	for _, body := range []any{
		map[string]any{"season": 1},
		map[string]any{"episode": 1},
		map[string]any{"season": -1, "episode": 1},
		map[string]any{"season": 1, "episode": 0},
		map[string]any{"season": 1, "episode": 10000},
		map[string]any{"season": 1.5, "episode": 2},
		map[string]any{},
	} {
		w := e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_episode_number")
	}
	w := e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", map[string]any{"season": 0, "episode": 9999})
	wantStatus(t, w, http.StatusOK)
}

func TestEpisodeNumberErrors(t *testing.T) {
	e := newEnv(t)
	series, _, ep := e.series("Hawkeye")
	num := map[string]int{"season": 1, "episode": 2}
	for _, m := range []string{"PUT", "DELETE"} {
		for _, id := range []int64{999, series} {
			w := e.adminDo(m, "/episodes/"+itoa(id)+"/number", num)
			wantStatus(t, w, http.StatusNotFound)
			wantError(t, w, "item_not_found")
		}
	}

	e.scanner.renumber = func(context.Context, int64) (int64, int64, error) { return 0, 0, scan.ErrBusy }
	w := e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", num)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "scan_busy")
	w = e.adminDo("DELETE", "/episodes/"+itoa(ep)+"/number", nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "scan_busy")

	e.scanner.renumber = func(context.Context, int64) (int64, int64, error) { return 0, 0, scan.ErrNotEpisode }
	w = e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", num)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")

	e.scanner.renumber = func(context.Context, int64) (int64, int64, error) { return 0, 0, errors.New("disk") }
	w = e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", num)
	wantStatus(t, w, http.StatusInternalServerError)

	e.scanner.renumber = nil
	_, release, ok := e.api.claimScan(context.Background(), e.lib)
	if !ok {
		t.Fatal("claim failed")
	}
	defer release()
	w = e.adminDo("PUT", "/episodes/"+itoa(ep)+"/number", num)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "library_scanning")
	w = e.adminDo("DELETE", "/episodes/"+itoa(ep)+"/number", nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "library_scanning")
}

func TestAdminDetailNumberSet(t *testing.T) {
	e := newEnv(t)
	series, _, ep := e.series("Hawkeye")
	numberSet := func() bool {
		t.Helper()
		w := e.adminDo("GET", "/items/"+itoa(series), nil)
		wantStatus(t, w, http.StatusOK)
		d := decodeBody[struct {
			Seasons []struct {
				Episodes []struct {
					ID        int64 `json:"id"`
					NumberSet *bool `json:"numberSet"`
				} `json:"episodes"`
			} `json:"seasons"`
		}](t, w)
		got := d.Seasons[0].Episodes[0]
		if got.ID != ep || got.NumberSet == nil {
			t.Fatalf("episode %+v", got)
		}
		return *got.NumberSet
	}
	if numberSet() {
		t.Error("numberSet without a stored number")
	}
	e.mustExec(`INSERT INTO episode_numbers(path, season, episode) SELECT path, 1, 1 FROM files WHERE item_id = ?`, ep)
	if !numberSet() {
		t.Error("numberSet false with a stored number")
	}
}
