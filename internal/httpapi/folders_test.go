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
		Name          string `json:"name"`
		Path          string `json:"path"`
		HasSubfolders bool   `json:"hasSubfolders"`
		InUse         bool   `json:"inUse"`
	} `json:"folders"`
	VideoFiles int  `json:"videoFiles"`
	Subfolders int  `json:"subfolders"`
	Truncated  bool `json:"truncated"`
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

func mkdirs(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func browse(e *env, p string) *httptest.ResponseRecorder {
	return e.adminDo("GET", "/folders?path="+url.QueryEscape(p), nil)
}

func browseQ(e *env, p, q string) *httptest.ResponseRecorder {
	return e.adminDo("GET", "/folders?path="+url.QueryEscape(p)+"&q="+url.QueryEscape(q), nil)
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
	touch(t, filepath.Join(e.media, "Loose2.MKV"))
	touch(t, filepath.Join(e.media, ".hidden.mkv"))
	touch(t, filepath.Join(e.media, "readme.txt"))
	if err := os.Symlink(os.TempDir(), filepath.Join(e.media, "link")); err != nil {
		t.Fatal(err)
	}
	// newEnv seeds a library at <media>/movies.
	w := e.adminDo("GET", "/folders", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[folderListing](t, w)
	if got.Path != e.media || got.Parent != nil || len(got.Folders) != 2 || got.Truncated {
		t.Fatalf("got %+v", got)
	}
	if got.VideoFiles != 2 || got.Subfolders != 2 {
		t.Fatalf("own counts: %d video files, %d subfolders; want 2, 2", got.VideoFiles, got.Subfolders)
	}
	m, s := got.Folders[0], got.Folders[1]
	if s.Name != "Series" || s.HasSubfolders || s.InUse || m.Name != "movies" {
		t.Fatalf("series: %+v", s)
	}
	if !m.HasSubfolders || !m.InUse || m.Path != filepath.Join(e.media, "movies") {
		t.Fatalf("movies: %+v", m)
	}

	w = browse(e, filepath.Join(e.media, "movies"))
	wantStatus(t, w, http.StatusOK)
	got = decodeBody[folderListing](t, w)
	if got.Parent == nil || *got.Parent != e.media || len(got.Folders) != 1 || !got.Folders[0].InUse ||
		got.VideoFiles != 1 || got.Subfolders != 1 {
		t.Fatalf("movies listing: %+v", got)
	}
}

func TestFolderNoRecursiveCounting(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// Only hidden or non-folder entries below "deep/a": no subfolders.
	touch(t, filepath.Join(e.media, "deep", "a", "x.mkv"))
	touch(t, filepath.Join(e.media, "deep", "a", ".hid", "y.mkv"))
	touch(t, filepath.Join(e.media, "deep", "b", "c", "d", "z.mkv"))
	got := decodeBody[folderListing](t, browse(e, filepath.Join(e.media, "deep")))
	if len(got.Folders) != 2 || got.Folders[0].HasSubfolders || !got.Folders[1].HasSubfolders {
		t.Fatalf("%+v", got)
	}
	if got.VideoFiles != 0 || got.Subfolders != 2 {
		t.Fatalf("own counts %+v", got)
	}
}

func TestFolderFilter(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	for _, n := range []string{"Alien", "Aliens", "Barbie", "The Alienist", "ZZZ"} {
		mkdirs(t, filepath.Join(e.media, "f", n))
	}
	touch(t, filepath.Join(e.media, "f", "alien.mkv"))
	got := decodeBody[folderListing](t, browseQ(e, filepath.Join(e.media, "f"), "  aLIEN "))
	var names []string
	for _, f := range got.Folders {
		names = append(names, f.Name)
	}
	if fmt.Sprint(names) != "[Alien Aliens The Alienist]" {
		t.Fatalf("filtered: %v", names)
	}
	// The own counts are of the whole folder, not the filtered rows.
	if got.Subfolders != 5 || got.VideoFiles != 1 || got.Truncated {
		t.Fatalf("%+v", got)
	}
	got = decodeBody[folderListing](t, browseQ(e, filepath.Join(e.media, "f"), "nothing"))
	if len(got.Folders) != 0 || got.Folders == nil {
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

func TestFolderManySubfoldersTruncated(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	for i := 0; i < 1050; i++ {
		mkdirs(t, filepath.Join(e.media, "d", fmt.Sprintf("s%04d", i)))
	}
	got := decodeBody[folderListing](t, browse(e, filepath.Join(e.media, "d")))
	if len(got.Folders) != 1000 || !got.Truncated || got.Folders[0].Name != "s0000" || got.Folders[999].Name != "s0999" {
		t.Fatalf("len=%d truncated=%v", len(got.Folders), got.Truncated)
	}
	if got.Subfolders != 1050 {
		t.Fatalf("subfolders = %d, want 1050", got.Subfolders)
	}
	// Filtered down below the cap: not truncated.
	got = decodeBody[folderListing](t, browseQ(e, filepath.Join(e.media, "d"), "s10"))
	if len(got.Folders) != 50 || got.Truncated {
		t.Fatalf("filtered: len=%d truncated=%v", len(got.Folders), got.Truncated)
	}
}

func TestFolderSubfolderBudget(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	old := subfolderEntryBudget
	subfolderEntryBudget = 50
	t.Cleanup(func() { subfolderEntryBudget = old })
	// More files than the budget and no folder: unknown, reported as true
	// so the folder can still be opened.
	for i := 0; i < 60; i++ {
		touch(t, filepath.Join(e.media, "big", fmt.Sprintf("f%03d.mkv", i)))
	}
	touch(t, filepath.Join(e.media, "small", "a.mkv"))
	got := decodeBody[folderListing](t, e.adminDo("GET", "/folders", nil))
	if len(got.Folders) != 2 || !got.Folders[0].HasSubfolders || got.Folders[1].HasSubfolders {
		t.Fatalf("%+v", got)
	}
}

func TestFolderUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t)
	e.setupAdmin()
	touch(t, filepath.Join(e.media, "ok", "sub", "a.mkv"))
	locked := filepath.Join(e.media, "locked")
	mkdirs(t, locked)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	got := decodeBody[folderListing](t, e.adminDo("GET", "/folders", nil))
	if len(got.Folders) != 2 {
		t.Fatalf("%+v", got)
	}
	for _, f := range got.Folders {
		if f.Name == "locked" && f.HasSubfolders {
			t.Fatalf("%+v", f)
		}
		if f.Name == "ok" && !f.HasSubfolders {
			t.Fatalf("%+v", f)
		}
	}
	w := browse(e, locked)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "folder_not_readable")
}

func TestFolderSymlinkInsideMedia(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	touch(t, filepath.Join(e.media, "real", "a.mkv"))
	touch(t, filepath.Join(e.media, "real", "sub", "c.mkv"))
	touch(t, filepath.Join(e.media, "real2", "x.mkv"))
	if err := os.Symlink(filepath.Join(e.media, "real", "sub"), filepath.Join(e.media, "real2", "subLink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(os.TempDir(), filepath.Join(e.media, "real3")); err != nil {
		t.Fatal(err)
	}
	mkdirs(t, filepath.Join(e.media, "outOnly"))
	if err := os.Symlink(os.TempDir(), filepath.Join(e.media, "outOnly", "outLink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.media, "real", "a.mkv"), filepath.Join(e.media, "alias.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.media, "real"), filepath.Join(e.media, "alias")); err != nil {
		t.Fatal(err)
	}
	got := decodeBody[folderListing](t, e.adminDo("GET", "/folders", nil))
	has := map[string]bool{}
	for _, f := range got.Folders {
		has[f.Name] = f.HasSubfolders
	}
	// real3 points outside the media folder and is left out; outOnly only
	// has a link to outside.
	want := map[string]bool{"alias": true, "real": true, "real2": true, "outOnly": false}
	if fmt.Sprint(has) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", has, want)
	}
	if got.VideoFiles != 1 { // the symlinked alias.mkv
		t.Fatalf("videoFiles = %d", got.VideoFiles)
	}
}

// With the shared budget used up a folder is not even opened: unknown,
// reported as true (also for a folder that cannot be read).
func TestFolderSharedBudgetBeforeOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t)
	e.setupAdmin()
	old := requestEntryBudget
	requestEntryBudget = 0
	t.Cleanup(func() { requestEntryBudget = old })
	locked := filepath.Join(e.media, "locked")
	mkdirs(t, locked)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	mkdirs(t, filepath.Join(e.media, "empty"))
	got := decodeBody[folderListing](t, e.adminDo("GET", "/folders", nil))
	if len(got.Folders) != 2 || !got.Folders[0].HasSubfolders || !got.Folders[1].HasSubfolders {
		t.Fatalf("%+v", got)
	}
}
