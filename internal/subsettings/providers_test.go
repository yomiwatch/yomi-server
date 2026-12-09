package subsettings

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

type fakeProvider struct {
	id        string
	available bool
}

func (f fakeProvider) Info() subprovider.Info {
	return subprovider.Info{ID: f.id, Name: f.id, Fields: []subprovider.Field{
		{Name: "user", Max: 128},
		{Name: "pass", Secret: true, Max: 256, Space: true},
	}}
}
func (f fakeProvider) Available() bool { return f.available }
func (f fakeProvider) Search(context.Context, subprovider.Config, subprovider.Query) ([]subprovider.Candidate, error) {
	return nil, nil
}
func (f fakeProvider) Download(context.Context, subprovider.Config, subprovider.Candidate) ([]byte, subprovider.Quota, error) {
	return nil, subprovider.Quota{}, nil
}
func (f fakeProvider) Test(context.Context, subprovider.Config) (*int, error) { return nil, nil }

func fakes() []subprovider.Provider {
	return []subprovider.Provider{fakeProvider{"a", true}, fakeProvider{"b", true}}
}

func check(t *testing.T, got []ProviderState, ids string, enabled []bool) {
	t.Helper()
	var g []string
	for i, s := range got {
		g = append(g, s.Provider.Info().ID)
		if s.Enabled != enabled[i] {
			t.Errorf("%s enabled = %v, want %v", g[i], s.Enabled, enabled[i])
		}
	}
	if strings.Join(g, ",") != ids {
		t.Fatalf("ids = %v, want %s", g, ids)
	}
}

func TestProvidersOrderFromSetting(t *testing.T) {
	got := Providers(getter(map[string]string{KeyProviders: `[{"id":"b","enabled":true},{"id":"a","enabled":false}]`}), fakes())
	check(t, got, "b,a", []bool{true, false})
}

func TestProvidersAppendsMissingDisabled(t *testing.T) {
	got := Providers(getter(map[string]string{KeyProviders: `[{"id":"b","enabled":true}]`}), fakes())
	check(t, got, "b,a", []bool{true, false})
}

func TestProvidersDropsUnknown(t *testing.T) {
	got := Providers(getter(map[string]string{KeyProviders: `[{"id":"zzz","enabled":true},{"id":"b","enabled":true}]`}), fakes())
	check(t, got, "b,a", []bool{true, false})
}

func TestProvidersNoSetting(t *testing.T) {
	check(t, Providers(getter(nil), fakes()), "a,b", []bool{false, false})
}

func TestProvidersBadJSON(t *testing.T) {
	check(t, Providers(getter(map[string]string{KeyProviders: "{"}), fakes()), "a,b", []bool{false, false})
}

func TestProvidersConfig(t *testing.T) {
	got := Providers(getter(map[string]string{"subprovider.a.user": "u"}), fakes())
	if got[0].Config["user"] != "u" || got[0].Config["pass"] != "" {
		t.Fatalf("config = %v", got[0].Config)
	}
}

func TestQuotaKey(t *testing.T) {
	if QuotaKey("a") != "subtitle_quota.a" {
		t.Fatal(QuotaKey("a"))
	}
}

func TestActive(t *testing.T) {
	s := ProviderState{Provider: fakeProvider{"a", true}, Enabled: true, Config: subprovider.Config{"user": "u", "pass": "p"}}
	if !s.Configured() || !s.Active() {
		t.Fatal("want configured and active")
	}
	s.Config = subprovider.Config{"user": "u", "pass": ""}
	if s.Configured() || s.Active() {
		t.Fatal("empty pass must not be configured")
	}
	s.Config = subprovider.Config{"user": "u", "pass": "p"}
	s.Provider = fakeProvider{"a", false}
	if s.Active() {
		t.Fatal("unavailable provider must not be active")
	}
	s.Provider = fakeProvider{"a", true}
	s.Enabled = false
	if s.Active() {
		t.Fatal("disabled must not be active")
	}
}

func TestConfiguredSkipsOptionalFields(t *testing.T) {
	s := ProviderState{Provider: optionalProvider{}, Enabled: true, Config: subprovider.Config{}}
	if !s.Configured() || !s.Active() {
		t.Fatal("a provider with only optional fields is configured without them")
	}
}

// optionalProvider has an optional account.
type optionalProvider struct{ fakeProvider }

func (optionalProvider) Info() subprovider.Info {
	return subprovider.Info{ID: "o", Name: "o", Fields: []subprovider.Field{{Name: "user", Optional: true}}}
}
func (optionalProvider) Available() bool { return true }

func TestValidField(t *testing.T) {
	user := subprovider.Field{Name: "user", Max: 128}
	pass := subprovider.Field{Name: "pass", Max: 256, Space: true}
	if !ValidField(user, strings.Repeat("x", 128)) || ValidField(user, strings.Repeat("x", 129)) {
		t.Error("max length")
	}
	if ValidField(user, "a b") {
		t.Error("space in user")
	}
	if !ValidField(pass, "a b") || ValidField(pass, "a\tb") || ValidField(pass, "\x01") {
		t.Error("password rules")
	}
}

func TestReadQuota(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	get := func(v string) Getter {
		return func(k string) (string, bool) { return v, k == QuotaKey("p") }
	}
	reset := now.Add(time.Hour).Unix()
	st := ReadQuota(get(fmt.Sprintf(`{"day":"2026-12-06","downloaded":3,"remaining":17,"resetAt":%d}`, reset)), "p", now)
	if st.Downloaded != 3 || st.Remaining == nil || *st.Remaining != 17 {
		t.Fatalf("today: %+v", st)
	}
	// A new UTC day starts the count again, the remaining quota stays.
	st = ReadQuota(get(fmt.Sprintf(`{"day":"2026-12-05","downloaded":3,"remaining":17,"resetAt":%d}`, reset)), "p", now)
	if st.Downloaded != 0 || st.Day != "2026-12-06" || st.Remaining == nil {
		t.Fatalf("new day: %+v", st)
	}
	// Past the reset the remaining quota is unknown.
	st = ReadQuota(get(fmt.Sprintf(`{"day":"2026-12-06","downloaded":3,"remaining":17,"resetAt":%d}`, now.Unix())), "p", now)
	if st.Remaining != nil || st.Downloaded != 3 {
		t.Fatalf("reset passed: %+v", st)
	}
	if st := ReadQuota(get(""), "q", now); st.Remaining != nil || st.Downloaded != 0 {
		t.Fatalf("none stored: %+v", st)
	}
}
