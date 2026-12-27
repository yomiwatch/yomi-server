package scan

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// How a trailer file is recognised (the conventions of Plex, Jellyfin and
// Kodi), which also says how its title is found.
type trailerRule int

const (
	notTrailer    trailerRule = iota
	trailerSuffix             // "Dune (2021)-trailer": with the video "Dune (2021)" in its folder
	trailerPlain              // "trailer": with the title of its folder
	trailerFolder             // any video in a "trailers" folder: with the title of the folder above
)

// trailerSuffixRe: a base name ending in -trailer, .trailer, _trailer or
// " trailer", optionally with digits; group 1 is the part before it.
var trailerSuffixRe = regexp.MustCompile(`(?i)^(.*[^-._ ])[-._ ]+trailer\d*$`)

// trailerAttachedRe: the suffix right after the name, without a space.
var trailerAttachedRe = regexp.MustCompile(`(?i)[^-._ ][-._]trailer\d*$`)

// trailerPlainRe: a base name that is only "trailer", optionally with digits.
var trailerPlainRe = regexp.MustCompile(`(?i)^trailer\d*$`)

// IsTrailerPath reports whether the video file at rel (inside the library,
// slash-separated) is a trailer rather than a movie or episode: its base
// name ends in "-trailer" (also ".trailer", "_trailer", " trailer",
// optionally with digits; with an episode code like S01E02 in the name
// only when attached: "-trailer", ".trailer" or "_trailer") or
// is "trailer", or it is inside a folder named "trailers" or "trailer".
// Case-insensitive.
func IsTrailerPath(rel string) bool {
	r, _, _ := classifyTrailer(rel)
	return r != notTrailer
}

// classifyTrailer is IsTrailerPath with the details: for trailerSuffix the
// base name of the video it goes with, for trailerFolder the folder (rel,
// "" for the library root) that holds the trailers folder.
func classifyTrailer(rel string) (rule trailerRule, video, container string) {
	dirs, base := splitRel(rel)
	for i := len(dirs) - 1; i >= 0; i-- {
		if d := strings.ToLower(dirs[i]); d == "trailers" || d == "trailer" {
			return trailerFolder, "", strings.Join(dirs[:i], "/")
		}
	}
	if trailerPlainRe.MatchString(base) {
		return trailerPlain, "", ""
	}
	// An episode title may end in the word ("S01E02 - Get Out of My
	// Trailer", "S01E03 - Trailer"): with an episode code in the name only
	// an attached suffix counts ("S01E02-trailer").
	m := trailerSuffixRe.FindStringSubmatch(base)
	if m != nil && (seRe.MatchString(base) || xRe.MatchString(base)) && !trailerAttachedRe.MatchString(base) {
		m = nil
	}
	if m != nil {
		return trailerSuffix, m[1], ""
	}
	return notTrailer, "", ""
}

// ownerFile is a movie or episode file of the library, for finding the
// title of a trailer.
type ownerFile struct {
	path   string
	item   int64
	kind   string // movie or episode
	series int64  // the series of an episode
}

// trailerOwners holds the files of a library, by folder.
type trailerOwners struct {
	root  string
	byDir map[string][]ownerFile
	all   []ownerFile
}

func (s *Scanner) loadTrailerOwners(ctx context.Context, lib int64, root string) (*trailerOwners, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.path, f.item_id, i.kind, COALESCE(sn.parent_id, 0) FROM files f
		JOIN items i ON i.id = f.item_id LEFT JOIN items sn ON sn.id = i.parent_id AND i.kind = 'episode'
		WHERE i.library_id = ? ORDER BY f.path`, lib)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	defer rows.Close()
	o := &trailerOwners{root: root, byDir: map[string][]ownerFile{}}
	for rows.Next() {
		var f ownerFile
		if err := rows.Scan(&f.path, &f.item, &f.kind, &f.series); err != nil {
			return nil, err
		}
		o.byDir[filepath.Dir(f.path)] = append(o.byDir[filepath.Dir(f.path)], f)
		o.all = append(o.all, f)
	}
	return o, rows.Err()
}

// owner returns the movie or series the trailer f belongs to, or 0 when
// that cannot be determined.
func (o *trailerOwners) owner(libKind string, f foundFile) int64 {
	rule, video, container := classifyTrailer(f.rel)
	dir := filepath.Dir(f.path)
	switch rule {
	case trailerSuffix:
		for _, v := range o.byDir[dir] {
			if !strings.EqualFold(strings.TrimSuffix(filepath.Base(v.path), filepath.Ext(v.path)), video) {
				continue
			}
			if v.kind == "movie" {
				return v.item
			}
			if v.kind == "episode" && v.series != 0 {
				return v.series
			}
		}
	case trailerFolder:
		dir = filepath.Join(o.root, filepath.FromSlash(container))
	case notTrailer:
		return 0
	}
	if libKind == "movies" {
		return o.singleMovie(dir)
	}
	return o.seriesBelow(dir)
}

// singleMovie is the movie with files directly in dir, when there is
// exactly one; else 0.
func (o *trailerOwners) singleMovie(dir string) int64 {
	var id int64
	for _, v := range o.byDir[dir] {
		if v.kind != "movie" {
			continue
		}
		if id != 0 && v.item != id {
			return 0
		}
		id = v.item
	}
	return id
}

// seriesBelow is the series with the most episode files in or below dir
// (the oldest of equals), or 0. The library root itself holds every
// series, so it gives none.
func (o *trailerOwners) seriesBelow(dir string) int64 {
	if dir == o.root {
		return 0
	}
	prefix := dir + string(filepath.Separator)
	n := map[int64]int{}
	for _, v := range o.all {
		if v.kind == "episode" && v.series != 0 && strings.HasPrefix(v.path, prefix) {
			n[v.series]++
		}
	}
	var best int64
	for id, c := range n {
		if best == 0 || c > n[best] || c == n[best] && id < best {
			best = id
		}
	}
	return best
}

type knownTrailer struct {
	itemID, size, mtime int64
}

// syncTrailers stores the trailer files found, with the movie or series
// each belongs to (after the movies and episodes are in place): a new or
// changed one is probed, one whose title cannot be determined is not
// stored. With full (a scan of the whole library) the stored trailers of
// the library that were not found, or no longer have a title, are removed.
// onFile is called with the number of trailers done after each one.
func (s *Scanner) syncTrailers(ctx context.Context, lib int64, libKind, root string, found []foundFile, full bool, onFile func(done int)) error {
	rows, err := s.db.QueryContext(ctx, `SELECT t.path, t.item_id, t.size, t.mtime FROM trailers t JOIN items i ON i.id = t.item_id WHERE i.library_id = ?`, lib)
	if err != nil {
		return fmt.Errorf("read trailers: %w", err)
	}
	known := map[string]knownTrailer{}
	for rows.Next() {
		var p string
		var k knownTrailer
		if err := rows.Scan(&p, &k.itemID, &k.size, &k.mtime); err != nil {
			rows.Close()
			return err
		}
		known[p] = k
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	keep := map[string]bool{}
	if len(found) > 0 {
		owners, err := s.loadTrailerOwners(ctx, lib, root)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		for i, f := range found {
			if err := ctx.Err(); err != nil {
				return err
			}
			k, exists := known[f.path]
			if age := now - f.mtime; age >= 0 && age < writeSettle {
				// Probably still being written: as it is until a later scan.
				keep[f.path] = exists
				onFile(i + 1)
				continue
			}
			owner := owners.owner(libKind, f)
			if owner == 0 {
				onFile(i + 1)
				continue
			}
			keep[f.path] = true
			if exists && k.size == f.size && k.mtime == f.mtime {
				if k.itemID != owner {
					if _, err := s.db.ExecContext(ctx, `UPDATE trailers SET item_id = ? WHERE path = ?`, owner, f.path); err != nil {
						return fmt.Errorf("update trailer: %w", err)
					}
				}
				onFile(i + 1)
				continue
			}
			probeJSON, problem := s.probe(ctx, f.path)
			if _, err := s.db.ExecContext(ctx, `INSERT INTO trailers(item_id, path, size, mtime, probe_json, problem) VALUES(?, ?, ?, ?, ?, ?)
				ON CONFLICT(path) DO UPDATE SET item_id = excluded.item_id, size = excluded.size, mtime = excluded.mtime,
				probe_json = excluded.probe_json, problem = excluded.problem`,
				owner, f.path, f.size, f.mtime, probeJSON, problem); err != nil {
				return fmt.Errorf("store trailer: %w", err)
			}
			onFile(i + 1)
		}
	}
	if !full {
		return nil
	}
	for p := range known {
		if keep[p] {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM trailers WHERE path = ?`, p); err != nil {
			return fmt.Errorf("remove trailer: %w", err)
		}
	}
	return nil
}
