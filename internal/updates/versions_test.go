package updates

import "testing"

const sample = `{
  "stable":     {"version": "0.2.0", "date": "2027-01-10", "notes": "https://example.test/v0.2.0", "highlights": ["a"]},
  "prerelease": {"version": "0.3.0-rc.1", "date": "2027-02-01", "notes": "https://example.test/rc", "highlights": []},
  "tv":      {"minServerApiLevel": 1, "planned": null},
  "connect": {"minServerApiLevel": 1, "planned": {"minServerApiLevel": 2, "from": "2028-03-01"}}
}`

func mustParse(t *testing.T, s string) Versions {
	t.Helper()
	v, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParse(t *testing.T) {
	v := mustParse(t, sample)
	if v.Stable == nil || v.Stable.Version != "0.2.0" || v.Stable.Highlights[0] != "a" {
		t.Fatalf("stable = %+v", v.Stable)
	}
	if v.Prerelease == nil || v.Prerelease.Version != "0.3.0-rc.1" {
		t.Fatalf("prerelease = %+v", v.Prerelease)
	}
	if v.TV.MinServerAPILevel != 1 || v.TV.Planned != nil {
		t.Fatalf("tv = %+v", v.TV)
	}
	if p := v.Connect.Planned; p == nil || p.MinServerAPILevel != 2 || p.From != "2028-03-01" {
		t.Fatalf("connect = %+v", v.Connect)
	}
	v = mustParse(t, `{"stable":{"version":"1.0.0"},"prerelease":null,"tv":{"minServerApiLevel":1},"connect":{"minServerApiLevel":1}}`)
	if v.Prerelease != nil {
		t.Fatal("prerelease should be nil")
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, s := range []string{
		``, `not json`, `[]`,
		`{"stable":{"version":"banana"}}`,
		`{"stable":{"version":"1.0.0"},"prerelease":{"version":"x"}}`,
	} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("Parse(%q) should fail", s)
		}
	}
}

func TestNewerStableIgnoresPrerelease(t *testing.T) {
	v := mustParse(t, sample)
	if r := v.Newer("0.1.0"); r == nil || r.Version != "0.2.0" {
		t.Fatalf("got %+v", r)
	}
	if r := v.Newer("0.2.0"); r != nil {
		t.Fatalf("got %+v", r)
	}
	if r := v.Newer("v0.2.0"); r != nil {
		t.Fatalf("got %+v", r)
	}
}

func TestNewerPrereleaseSeesBoth(t *testing.T) {
	v := mustParse(t, sample)
	if r := v.Newer("0.1.0-rc.1"); r == nil || r.Version != "0.3.0-rc.1" {
		t.Fatalf("got %+v", r)
	}
	if r := v.Newer("0.3.0-rc.1"); r != nil {
		t.Fatalf("got %+v", r)
	}
	if r := v.Newer("0.3.0-rc.0"); r == nil || r.Version != "0.3.0-rc.1" {
		t.Fatalf("got %+v", r)
	}
	// stable overtakes the prerelease
	v.Stable.Version = "0.3.0"
	if r := v.Newer("0.3.0-rc.1"); r == nil || r.Version != "0.3.0" {
		t.Fatalf("got %+v", r)
	}
	v.Prerelease = nil
	if r := v.Newer("0.2.0-rc.1"); r == nil || r.Version != "0.3.0" {
		t.Fatalf("got %+v", r)
	}
}

func TestNewerDevBuild(t *testing.T) {
	v := mustParse(t, sample)
	for _, cur := range []string{"dev", "", "abc"} {
		if r := v.Newer(cur); r != nil {
			t.Errorf("Newer(%q) = %+v", cur, r)
		}
	}
}

func TestParseNoStableYet(t *testing.T) {
	v := mustParse(t, `{"stable":null,"prerelease":{"version":"0.1.0-rc.1"},"tv":{"minServerApiLevel":1},"connect":{"minServerApiLevel":1}}`)
	if v.Stable != nil || v.Prerelease == nil || v.Prerelease.Version != "0.1.0-rc.1" {
		t.Fatalf("got %+v", v)
	}
	v = mustParse(t, `{}`)
	if v.Stable != nil || v.Prerelease != nil {
		t.Fatalf("got %+v", v)
	}
	if r := v.Newer("0.1.0"); r != nil {
		t.Fatalf("got %+v", r)
	}
}

func TestNewerPrereleaseOnly(t *testing.T) {
	v := mustParse(t, `{"stable":null,"prerelease":{"version":"0.1.0-rc.2"}}`)
	if r := v.Newer("0.1.0-rc.1"); r == nil || r.Version != "0.1.0-rc.2" {
		t.Fatalf("got %+v", r)
	}
	if r := v.Newer("0.0.9"); r != nil {
		t.Fatalf("stable current must get nil, got %+v", r)
	}
}
