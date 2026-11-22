package httpapi

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/scan"
)

// folderEntryBudget is the number of directory entries visited per listed
// folder when counting video files.
const folderEntryBudget = 10000

type folderJSON struct {
	Name             string `json:"name"`
	Path             string `json:"path"`
	VideoFiles       int    `json:"videoFiles"`
	VideoFilesCapped bool   `json:"videoFilesCapped"`
	Subfolders       int    `json:"subfolders"`
	InUse            bool   `json:"inUse"`
}

type foldersJSON struct {
	Path    string       `json:"path"`
	Parent  *string      `json:"parent"`
	Folders []folderJSON `json:"folders"`
}

// browseFolders lists the sub folders of a folder inside MediaDir.
func (a *API) browseFolders(w http.ResponseWriter, r *http.Request) {
	media := filepath.Clean(a.cfg.MediaDir)
	p := media
	if q := strings.TrimSpace(r.URL.Query().Get("path")); q != "" {
		p = filepath.Clean(q)
	}
	rmedia := resolve(media)
	if a.cfg.MediaDir == "" || !filepath.IsAbs(p) || !within(media, p) || !within(rmedia, resolve(p)) {
		writeError(w, http.StatusBadRequest, apierr.CodePathOutsideMedia, "the folder must be inside "+media)
		return
	}
	fi, err := os.Stat(p)
	switch {
	case os.IsNotExist(err):
		writeError(w, http.StatusNotFound, apierr.CodeFolderNotFound, "this folder does not exist")
		return
	case err != nil:
		a.internal(w, err)
		return
	case !fi.IsDir():
		writeError(w, http.StatusBadRequest, apierr.CodePathNotFolder, "this is not a folder")
		return
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		a.internal(w, err)
		return
	}

	var libs []string
	rows, err := a.db.QueryContext(r.Context(), `SELECT path FROM libraries`)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var lp string
		if err := rows.Scan(&lp); err != nil {
			a.internal(w, err)
			return
		}
		libs = append(libs, filepath.Clean(lp), resolve(filepath.Clean(lp)))
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}

	out := foldersJSON{Path: p, Folders: []folderJSON{}}
	if p != media {
		parent := filepath.Dir(p)
		out.Parent = &parent
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		child := filepath.Join(p, e.Name())
		rchild := resolve(child)
		if fi, err := os.Stat(child); err != nil || !fi.IsDir() || !within(rmedia, rchild) {
			continue
		}
		f := folderJSON{Name: e.Name(), Path: child}
		f.VideoFiles, f.VideoFilesCapped, f.Subfolders = countVideos(child)
		for _, l := range libs {
			if within(l, child) || within(child, l) || within(l, rchild) || within(rchild, l) {
				f.InUse = true
				break
			}
		}
		out.Folders = append(out.Folders, f)
	}
	sort.SliceStable(out.Folders, func(i, j int) bool {
		return strings.ToLower(out.Folders[i].Name) < strings.ToLower(out.Folders[j].Name)
	})
	writeJSON(w, http.StatusOK, out)
}

// countVideos counts video files below dir (symlinked directories are not
// followed) and the visible sub folders directly in it. It stops after
// folderEntryBudget visited entries.
func countVideos(dir string) (videos int, capped bool, subfolders int) {
	visited := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if path == dir {
			return nil
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if visited++; visited > folderEntryBudget {
			capped = true
			return fs.SkipAll
		}
		if d.IsDir() {
			if filepath.Dir(path) == dir && !strings.HasPrefix(d.Name(), ".") {
				subfolders++
			}
			return nil
		}
		if scan.IsVideoFile(d.Name()) {
			videos++
		}
		return nil
	})
	return
}
