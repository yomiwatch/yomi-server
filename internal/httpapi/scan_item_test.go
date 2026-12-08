package httpapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/scan"
)

func TestScanItem(t *testing.T) {
	e := newEnv(t)
	item, _ := e.movie("Dune", probeH264, "")
	w := e.adminDo("POST", "/items/"+itoa(item)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[map[string]any](t, w)
	if got["updated"] != float64(1) || got["added"] != float64(0) || got["gone"] != false {
		t.Fatalf("body = %v", got)
	}
	e.api.Wait()
	if len(e.scanner.titles) != 1 || e.scanner.titles[0] != item {
		t.Fatalf("scanned titles %v", e.scanner.titles)
	}
	if e.matcher.enriched != 0 {
		t.Errorf("enriched without new files")
	}
}

func TestScanItemAddedFilesAreMatched(t *testing.T) {
	e := newEnv(t)
	item, _ := e.movie("Dune", probeH264, "")
	e.scanner.scanTitle = func(context.Context, int64) (scan.Result, error) { return scan.Result{Added: 1}, nil }
	wantStatus(t, e.adminDo("POST", "/items/"+itoa(item)+"/scan", map[string]string{}), http.StatusOK)
	e.api.Wait()
	if e.matcher.enriched != 1 {
		t.Fatalf("enriched %d times, want 1", e.matcher.enriched)
	}
}

func TestScanItemGone(t *testing.T) {
	e := newEnv(t)
	item, _ := e.movie("Dune", probeH264, "")
	e.scanner.scanTitle = func(ctx context.Context, id int64) (scan.Result, error) {
		if _, err := e.db.Exec(`DELETE FROM items WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		return scan.Result{Removed: 1}, nil
	}
	w := e.adminDo("POST", "/items/"+itoa(item)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]any](t, w); got["gone"] != true || got["removed"] != float64(1) {
		t.Fatalf("body = %v", got)
	}
}

func TestScanItemErrors(t *testing.T) {
	e := newEnv(t)
	item, _ := e.movie("Dune", probeH264, "")

	w := e.adminDo("POST", "/items/999/scan", map[string]string{})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")

	e.scanner.scanTitle = func(context.Context, int64) (scan.Result, error) { return scan.Result{}, scan.ErrBusy }
	w = e.adminDo("POST", "/items/"+itoa(item)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "scan_busy")

	e.scanner.scanTitle = func(context.Context, int64) (scan.Result, error) {
		return scan.Result{}, errors.New("folder unreadable")
	}
	w = e.adminDo("POST", "/items/"+itoa(item)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusInternalServerError)
	wantError(t, w, "title_scan_failed")

	_, release, ok := e.api.claimScan(context.Background(), e.lib)
	if !ok {
		t.Fatal("claim failed")
	}
	defer release()
	w = e.adminDo("POST", "/items/"+itoa(item)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "library_scanning")
}
