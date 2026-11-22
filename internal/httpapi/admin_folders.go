package httpapi

import (
	"errors"
	"io"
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
	// folderEntryBudget: entries visited per listed folder.
	folderEntryBudget = 10000
	// requestEntryBudget: entries visited by all counting walks together.
	requestEntryBudget = 50000
)

// maxListedFolders is the number of folders one response lists at most.
const maxListedFolders = 500

type folderJSON struct {
	Name             string `json:"name"`
	Path             string `json:"path"`
	VideoFiles       int    `json:"videoFiles"`
	VideoFilesCapped bool   `json:"videoFilesCapped"`
	Subfolders       int    `json:"subfolders"`
	InUse            bool   `json:"inUse"`
	Unreadable       bool   `json:"unreadable"`
}

type foldersJSON struct {
	Path    string       `json:"path"`
	Parent  *string      `json:"parent"`
	Folders []folderJSON `json:"folders"`
	// Truncated: more than maxListedFolders folders exist; the rest is left out.
	Truncated bool `json:"truncated"`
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
		rchild, ok := listableFolder(rmedia, child, e.Name())
		if !ok {
			continue
		}
		if len(out.Folders) == maxListedFolders {
			out.Truncated = true
			break
		}
		f := folderJSON{Name: e.Name(), Path: child}
		f.VideoFiles, f.VideoFilesCapped, f.Subfolders, f.Unreadable = countVideos(rchild, rmedia, &budget)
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

// listableFolder reports whether path (an entry called name) is a visible
// folder whose real location is inside rmedia, and returns that location.
func listableFolder(rmedia, path, name string) (string, bool) {
	if strings.HasPrefix(name, ".") {
		return "", false
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return "", false
	}
	r := resolve(path)
	return r, within(rmedia, r)
}

// countVideos counts video files below dir (a resolved path; directory
// symlinks below it are not followed) and the folders directly in it that
// listableFolder accepts. It stops after folderEntryBudget visited entries,
// or when the shared request budget is used up (capped is then true). dir
// that cannot be read is reported as unreadable.
func countVideos(dir, rmedia string, shared *int) (videos int, capped bool, subfolders int, unreadable bool) {
	visited := 0
	stack := []string{dir}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		f, err := os.Open(cur)
		if err != nil {
			if cur == dir {
				unreadable = true
				return
			}
			continue
		}
		for {
			batch, err := f.ReadDir(256)
			for _, d := range batch {
				if visited >= folderEntryBudget || *shared <= 0 {
					f.Close()
					return videos, true, subfolders, false
				}
				visited++
				*shared--
				path := filepath.Join(cur, d.Name())
				if cur == dir {
					if _, ok := listableFolder(rmedia, path, d.Name()); ok {
						subfolders++
					}
				}
				if d.IsDir() {
					stack = append(stack, path)
				} else if scan.IsVideoFile(d.Name()) {
					videos++
				}
			}
			if err != nil {
				if err != io.EOF && cur == dir && len(stack) == 0 && visited == 0 {
					unreadable = true
				}
				break
			}
		}
		f.Close()
	}
	return
}
