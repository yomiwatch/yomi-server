package catalog

import "testing"

// The backdrop's focus comes with the images; an episode has its series'.
func TestBackdropFocus(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	m := s.movie("Alpha")
	series, eps := s.series("Show", 1)
	plain := s.movie("Beta")
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE items SET backdrop = ? WHERE id = ?`, []any{"bAlpha", m}},
		{`UPDATE items SET backdrop = ? WHERE id = ?`, []any{"bShow", series}},
		{`UPDATE items SET backdrop = ? WHERE id = ?`, []any{"bBeta", plain}},
		{`INSERT INTO image_focus(key, x, y) VALUES('bAlpha', 0.8, 0.2), ('bShow', 0.3, 0.6)`, nil},
	} {
		if _, err := s.d.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		id   int64
		want *Focus
	}{{m, &Focus{0.8, 0.2}}, {eps[0], &Focus{0.3, 0.6}}, {plain, nil}} {
		d, err := c.Detail(ctx, pid, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		got := d.Images.BackdropFocus
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("item %d: focus %+v, want %+v", tc.id, got, tc.want)
		}
	}
}
