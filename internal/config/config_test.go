package config

import (
	"reflect"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestStandaarden(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		ConfigDir: "/config", MediaDir: "/media", TranscodeDir: "/transcode",
		HTTPSPort: 8443, HTTPPort: 8096, ConnectURL: "https://connect.yomi.watch",
		FFmpeg: "ffmpeg", FFprobe: "ffprobe", MaxTranscodes: 2,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v want %+v", c, want)
	}
}

func TestEigenWaarden(t *testing.T) {
	c, err := Load(env(map[string]string{
		"YOMI_CONFIG_DIR": "/c", "YOMI_HTTPS_PORT": "9443", "YOMI_ADVERTISE_IP": "192.168.1.5",
		"YOMI_MAX_TRANSCODES": "4", "YOMI_TMDB_KEY": "abc", "YOMI_CUSTOM_URL": "https://tv.example.com", "YOMI_ACME_STAGING": "1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ConfigDir != "/c" || c.HTTPSPort != 9443 || c.AdvertiseIP != "192.168.1.5" || c.MaxTranscodes != 4 || c.BuiltinTMDBKey != "abc" || !c.ACMEStaging {
		t.Fatalf("%+v", c)
	}
}

func TestFouten(t *testing.T) {
	cases := map[string]map[string]string{
		"YOMI_HTTPS_PORT":     {"YOMI_HTTPS_PORT": "0"},
		"YOMI_HTTP_PORT":      {"YOMI_HTTP_PORT": "abc"},
		"YOMI_HTTPS_PORT ":    {"YOMI_HTTPS_PORT": "70000"},
		"verschillend":        {"YOMI_HTTPS_PORT": "8096"},
		"YOMI_ADVERTISE_IP":   {"YOMI_ADVERTISE_IP": "8.8.8.8"},
		"YOMI_CUSTOM_URL":     {"YOMI_CUSTOM_URL": "http://tv.example.com"},
		"YOMI_MAX_TRANSCODES": {"YOMI_MAX_TRANSCODES": "0"},
	}
	for naam, m := range cases {
		_, err := Load(env(m))
		if err == nil {
			t.Errorf("%s: verwachtte fout", naam)
			continue
		}
		if k := strings.TrimSpace(naam); strings.HasPrefix(k, "YOMI_") && !strings.Contains(err.Error(), k) {
			t.Errorf("%s: fout noemt variabele niet: %v", naam, err)
		}
	}
}

func TestACMEStagingAlleenMet1(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "ja": false, "1": true, " 1 ": true} {
		c, err := Load(env(map[string]string{"YOMI_ACME_STAGING": v}))
		if err != nil || c.ACMEStaging != want {
			t.Errorf("%q: %v, %v", v, c.ACMEStaging, err)
		}
	}
}

func TestAdminHosts(t *testing.T) {
	c, err := Load(env(map[string]string{"YOMI_ADMIN_HOSTS": " tower.local, Yomi.LAN ,,"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"tower.local", "Yomi.LAN"}; !reflect.DeepEqual(c.AdminHosts, want) {
		t.Fatalf("AdminHosts = %q, wil %q", c.AdminHosts, want)
	}
	for _, bad := range []string{"tower:8096", "http://tower", "a b", "tower/x"} {
		if _, err := Load(env(map[string]string{"YOMI_ADMIN_HOSTS": bad})); err == nil || !strings.Contains(err.Error(), "YOMI_ADMIN_HOSTS") {
			t.Errorf("YOMI_ADMIN_HOSTS=%q: fout = %v, wil een fout over YOMI_ADMIN_HOSTS", bad, err)
		}
	}
}
