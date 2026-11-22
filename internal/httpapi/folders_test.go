package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

type folderListing struct {
	Path    string  `json:"path"`
	Parent  *string `json:"parent"`
	Folders []struct {
		Name             string `json:"name"`
		Path             string `json:"path"`
		VideoFiles       int    `json:"videoFiles"`
		VideoFilesCapped bool   `json:"videoFilesCapped"`
		Subfolders       int    `json:"subfolders"`
		InUse            bool   `json:"inUse"`
	} `json:"folders"`
}

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func browse(e *env, p string) *httptest.ResponseRecorder {
	return e.adminDo("GET", "/folders?path="+url.QueryEscape(p), nil)
}

func TestFolderListing(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	touch(t, filepath.Join(e.media, "movies", "a.mkv"))
	touch(t, filepath.Join(e.media, "movies", "sub", "b.MP4"))
	touch(t, filepath.Join(e.media, "movies", "sub", "notes.txt"))
	touch(t, filepath.Join(e.media, "Series", "c.avi"))
	touch(t, filepath.Join(e.media, ".hidden", "d.mkv"))
	touch(t, filepath.Join(e.media, "loose.mkv"))
	if err := os.Symlink(os.TempDir(), filepath.Join(e.media, "link")); err != nil {
		t.Fatal(err)
	}
	// newEnv seeds a library at <media>/movies.
	w := e.adminDo("GET", "/folders", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[folderListing](t, w)
	if got.Path != e.media || got.Parent != nil || len(got.Folders) != 2 {
		t.Fatalf("got %+v", got)
	}
	m, s := got.Folders[0], got.Folders[1]
	if s.Name != "Series" || s.VideoFiles != 1 || s.InUse || m.Name != "movies" {
		t.Fatalf("series: %+v", s)
	}
	if m.VideoFiles != 2 || m.Subfolders != 1 || !m.InUse || m.VideoFilesCapped || m.Path != filepath.Join(e.media, "movies") {
		t.Fatalf("movies: %+v", m)
	}

	w = browse(e, filepath.Join(e.media, "movies"))
	wantStatus(t, w, http.StatusOK)
	got = decodeBody[folderListing](t, w)
	if got.Parent == nil || *got.Parent != e.media || len(got.Folders) != 1 || !got.Folders[0].InUse {
		t.Fatalf("movies listing: %+v", got)
	}
}

func TestFolderContainsLibraryIsInUse(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	touch(t, filepath.Join(e.media, "all", "movies", "a.mkv"))
	if _, err := e.db.Exec(`UPDATE libraries SET path = ?`, filepath.Join(e.media, "all", "movies")); err != nil {
		t.Fatal(err)
	}
	got := decodeBody[folderListing](t, e.adminDo("GET", "/folders", nil))
	if len(got.Folders) != 1 || !got.Folders[0].InUse {
		t.Fatalf("%+v", got)
	}
}

func TestFolderErrors(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	touch(t, filepath.Join(e.media, "file.mkv"))
	if err := os.Symlink(os.TempDir(), filepath.Join(e.media, "link")); err != nil {
		t.Fatal(err)
	}
	wantError(t, browse(e, e.media+"/../etc"), "path_outside_media")
	wantError(t, browse(e, "/etc"), "path_outside_media")
	wantError(t, browse(e, filepath.Join(e.media, "link")), "path_outside_media")
	wantError(t, browse(e, filepath.Join(e.media, "file.mkv")), "path_not_folder")
	w := browse(e, filepath.Join(e.media, "missing"))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "folder_not_found")
}

func TestFolderCapped(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	big := filepath.Join(e.media, "big")
	if err := os.MkdirAll(big, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10050; i++ {
		touch(t, filepath.Join(big, fmt.Sprintf("f%05d.mkv", i)))
	}
	got := decodeBody[folderListing](t, e.adminDo("GET", "/folders", nil))
	if len(got.Folders) != 1 || !got.Folders[0].VideoFilesCapped || got.Folders[0].VideoFiles != 10000 {
		t.Fatalf("%+v", got)
	}
}
