package httpapi

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/scan"
)

// Work limits of one request. Variables so tests can lower them.
var (
	// subfolderEntryBudget: entries read per listed folder to find out
	// whether it has a subfolder.
	subfolderEntryBudget = 2000
	// requestEntryBudget: entries read by all those checks together.
	requestEntryBudget = 50000
)

// maxListedFolders is the number of folders one response lists at most.
const maxListedFolders = 1000

type folderJSON struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// HasSubfolders: the folder has a visible subfolder (also true when
	// that could not be determined within the work limits).
	HasSubfolders bool `json:"hasSubfolders"`
	InUse         bool `json:"inUse"`
}

type foldersJSON struct {
	Path    string       `json:"path"`
	Parent  *string      `json:"parent"`
	Folders []folderJSON `json:"folders"`
	// VideoFiles and Subfolders count what is directly in Path (not
	// filtered by q).
	VideoFiles int `json:"videoFiles"`
	Subfolders int `json:"subfolders"`
	// Truncated: more than maxListedFolders folders match; the rest is left out.
	Truncated bool `json:"truncated"`
}

// browseFolders: GET /folders?path=&q= lists the subfolders of a folder
// inside MediaDir whose name contains q (case-insensitive), without
// looking deeper than one level below them.
func (a *API) browseFolders(w http.ResponseWriter, r *http.Request) {
	media := filepath.Clean(a.cfg.MediaDir)
	p := media
	if q := strings.TrimSpace(r.URL.Query().Get("path")); q != "" {
		p = filepath.Clean(q)
	}
	filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	rmedia := resolve(media)
	if a.cfg.MediaDir == "" || !filepath.IsAbs(p) || !within(media, p) || !within(rmedia, resolve(p)) {
		writeError(w, http.StatusBadRequest, apierr.CodePathOutsideMedia, "the folder must be inside "+media)
		return
	}
	fi, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		writeError(w, http.StatusNotFound, apierr.CodeFolderNotFound, "this folder does not exist")
		return
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.ELOOP):
		writeError(w, http.StatusForbidden, apierr.CodeFolderNotReadable, "this folder cannot be read")
		return
	case err != nil:
		a.internal(w, err)
		return
	case !fi.IsDir():
		writeError(w, http.StatusBadRequest, apierr.CodePathNotFolder, "this is not a folder")
		return
	}
	entries, err := os.ReadDir(p)
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.ELOOP) {
		writeError(w, http.StatusForbidden, apierr.CodeFolderNotReadable, "this folder cannot be read")
		return
	} else if err != nil {
		a.internal(w, err)
		return
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})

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
	budget := requestEntryBudget
	for _, e := range entries {
		child := filepath.Join(p, e.Name())
		rchild, ok := listableFolder(rmedia, child, e)
		if !ok {
			if isVideoEntry(child, e) {
				out.VideoFiles++
			}
			continue
		}
		out.Subfolders++
		if filter != "" && !strings.Contains(strings.ToLower(e.Name()), filter) {
			continue
		}
		if len(out.Folders) == maxListedFolders {
			out.Truncated = true
			continue // keep counting
		}
		f := folderJSON{Name: e.Name(), Path: child, HasSubfolders: hasSubfolder(rchild, rmedia, &budget)}
		for _, l := range libs {
			if within(l, child) || within(child, l) || within(l, rchild) || within(rchild, l) {
				f.InUse = true
				break
			}
		}
		out.Folders = append(out.Folders, f)
	}
	writeJSON(w, http.StatusOK, out)
}

// isVideoEntry reports whether entry e at path is a visible video file
// (or a symlink to a file), as the scanner would pick it up.
func isVideoEntry(path string, e fs.DirEntry) bool {
	if strings.HasPrefix(e.Name(), ".") || !scan.IsVideoFile(e.Name()) {
		return false
	}
	if e.Type().IsRegular() {
		return true
	}
	if e.Type()&fs.ModeSymlink == 0 {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// listableFolder reports whether entry e at path is a visible folder
// (or a symlink to one) whose real location is inside rmedia, and returns
// that location.
func listableFolder(rmedia, path string, e fs.DirEntry) (string, bool) {
	if strings.HasPrefix(e.Name(), ".") || !e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
		return "", false
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return "", false
	}
	r := resolve(path)
	return r, within(rmedia, r)
}

// hasSubfolder reports whether dir (a resolved path) has a folder that
// listableFolder accepts. It reads at most subfolderEntryBudget entries,
// and no more than the shared request budget allows; when a budget runs
// out first the answer is true (unknown: the folder can still be opened).
// A folder that cannot be read has none.
func hasSubfolder(dir, rmedia string, shared *int) bool {
	if *shared <= 0 {
		return true
	}
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	visited := 0
	for {
		batch, err := f.ReadDir(256)
		for _, d := range batch {
			if visited >= subfolderEntryBudget || *shared <= 0 {
				return true
			}
			visited++
			*shared--
			if _, ok := listableFolder(rmedia, filepath.Join(dir, d.Name()), d); ok {
				return true
			}
		}
		if err != nil { // io.EOF or a read error
			return false
		}
	}
}
