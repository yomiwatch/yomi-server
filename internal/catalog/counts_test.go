package catalog

import (
	"context"
	"database/sql"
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

// TestCountsQueryUsesIndexes guards against a plan that compares every
// series with every episode (seconds with a few thousand episodes, which
// held the database connection and with it every admin request).
func TestCountsQueryUsesIndexes(t *testing.T) {
	_, s := newSeed(t)
	rows, err := s.d.Query(`EXPLAIN QUERY PLAN ` + countsQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, d := range plan {
		// The three outer loops over items are fine (once per poll at
		// most); a nested scan or an automatic index is not.
		if strings.Contains(d, "AUTOMATIC") || (strings.HasPrefix(d, "SCAN") && d != "SCAN i" && d != "SCAN CONSTANT ROW") {
			t.Fatalf("counts query plan has %q:\n%s", d, strings.Join(plan, "\n"))
		}
	}
}

// TestSeriesQueriesUseIndexes: the TV's series lists check every series
// for a playable episode; SQLite must find those episodes through
// items_parent_id, not through an automatic index on kind (which compares
// every series with every episode).
func TestSeriesQueriesUseIndexes(t *testing.T) {
	_, s := newSeed(t)
	s.series("Show", 2)
	for name, q := range map[string]string{
		"list":  baseSelect + `WHERE i.kind = 'series' AND ` + visibleCond + ` LIMIT 50`,
		"count": `SELECT COUNT(*) FROM items i WHERE i.kind = 'series' AND ` + visibleCond,
		"unwatched": `SELECT COUNT(*) FROM items i WHERE i.kind = 'series' AND ` + visibleCond +
			` AND EXISTS (SELECT 1 ` + episodesOf + `)`,
	} {
		rows, err := s.d.Query(`EXPLAIN QUERY PLAN `+q, sql.Named("pid", int64(0)))
		if err != nil {
			t.Fatal(name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		for _, d := range plan {
			if strings.Contains(d, "AUTOMATIC") {
				t.Fatalf("%s: plan has %q:\n%s", name, d, strings.Join(plan, "\n"))
			}
		}
	}
}
