package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

func TestCountsPlayableOnly(t *testing.T) {
	c, s := newSeed(t)
	s.movie("Good")
	bad := s.item("movie", 0, "Broken", nil, nil)
	s.file(bad, "/media/movies/broken.mkv", probeH264, "no video stream")
	s.series("Seasons", 2) // episodes under a season
	direct := s.item("series", 0, "Direct", nil, nil)
	ep := s.item("episode", direct, "Direct ep", nil, 1) // episode right under the series
	s.file(ep, "/media/series/direct/1.mkv", probeH264, "")
	empty := s.item("series", 0, "Empty", nil, nil)
	season := s.item("season", empty, "Season 1", 1, nil)
	bep := s.item("episode", season, "Empty ep", 1, 1)
	s.file(bep, "/media/series/empty/1.mkv", "", "") // not probed

	n, err := c.Counts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != (Counts{Movies: 1, Series: 2, Episodes: 3}) {
		t.Fatalf("counts = %+v; want 1 movie, 2 series, 3 episodes", n)
	}
}

type planRow struct {
	id, parent int
	detail     string
}

// checkPlan fails when the plan of q (args bound) uses an automatic index,
// scans a table inside a correlated subquery (once per outer row), or scans
// a table as the inner loop of a join. One outer SCAN per (uncorrelated)
// query level is fine.
func checkPlan(t *testing.T, d *sql.DB, name, q string, args ...any) {
	t.Helper()
	rows, err := d.Query(`EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(name, err)
	}
	defer rows.Close()
	var plan []planRow
	byID := map[int]planRow{}
	for rows.Next() {
		var r planRow
		var notused int
		if err := rows.Scan(&r.id, &r.parent, &notused, &r.detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, r)
		byID[r.id] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	dump := func() string {
		var b strings.Builder
		for _, r := range plan {
			fmt.Fprintf(&b, "%d<-%d %s\n", r.id, r.parent, r.detail)
		}
		return b.String()
	}
	loopsUnder := map[int]int{} // SCAN/SEARCH loops seen so far per parent
	for _, r := range plan {
		isLoop := strings.HasPrefix(r.detail, "SCAN ") || strings.HasPrefix(r.detail, "SEARCH ")
		if strings.Contains(r.detail, "AUTOMATIC") {
			t.Fatalf("%s: automatic index %q:\n%s", name, r.detail, dump())
		}
		if strings.HasPrefix(r.detail, "SCAN ") && r.detail != "SCAN CONSTANT ROW" {
			for p := r.parent; p != 0; p = byID[p].parent {
				if strings.HasPrefix(byID[p].detail, "CORRELATED") {
					t.Fatalf("%s: %q inside a correlated subquery:\n%s", name, r.detail, dump())
				}
			}
			if loopsUnder[r.parent] > 0 {
				t.Fatalf("%s: %q as an inner loop:\n%s", name, r.detail, dump())
			}
		}
		if isLoop {
			loopsUnder[r.parent]++
		}
	}
}

// TestCountsQueryUsesIndexes guards against a plan that compares every
// series with every episode (seconds with a few thousand episodes, which
// held the database connection and with it every admin request).
func TestCountsQueryUsesIndexes(t *testing.T) {
	_, s := newSeed(t)
	checkPlan(t, s.d, "counts", countsQuery)
}

// TestListQueriesUseIndexes: the TV's lists check every title for a
// playable episode or file; SQLite must find those through items_parent_id
// and files_item_id. The queries are exactly the ones List runs.
func TestListQueriesUseIndexes(t *testing.T) {
	_, s := newSeed(t)
	s.series("Show", 2)
	s.movie("Film")
	for _, kind := range []string{"movie", "series"} {
		for _, filter := range []string{"all", "unwatched"} {
			for _, sort := range []string{"recent", "title"} {
				where, order, err := listClauses(ListQuery{Kind: kind, Filter: filter, Sort: sort})
				if err != nil {
					t.Fatal(err)
				}
				name := kind + "/" + filter + "/" + sort
				pid := sql.Named("pid", int64(0))
				checkPlan(t, s.d, name+" count", `SELECT COUNT(*) FROM items i
		LEFT JOIN progress p ON p.item_id = i.id AND p.profile_id = @pid `+where, pid, kind)
				checkPlan(t, s.d, name+" page", baseSelect+where+order+` LIMIT ? OFFSET ?`, pid, kind, 50, 0)
			}
		}
	}
}
