package config

import (
	"reflect"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	stubDockerenv(t, false)
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		ConfigDir: "/config", MediaDir: "/media", TranscodeDir: "/transcode",
		Port: 8098, ConnectURL: "https://connect.yomi.watch",
		FFmpeg: "ffmpeg", FFprobe: "ffprobe", MaxTranscodes: 2,
		Hosting: HostingAuto, Install: InstallLinux,
		UpdateURL: "https://yomi.watch/versions.json",
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v want %+v", c, want)
	}
}

func TestCustomValues(t *testing.T) {
	c, err := Load(env(map[string]string{
		"YOMI_CONFIG_DIR": "/c", "YOMI_PORT": "9443", "YOMI_ADVERTISE_IP": "192.168.1.5",
		"YOMI_MAX_TRANSCODES": "4", "YOMI_TMDB_KEY": "abc", "YOMI_OPENSUBTITLES_API_KEY": "osk", "YOMI_CUSTOM_URL": "https://tv.example.com", "YOMI_ACME_STAGING": "1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Hosting != HostingAuto {
		t.Fatalf("hosting %q", c.Hosting)
	}
	if p, err := Load(env(map[string]string{"YOMI_HOSTING": "public"})); err != nil || p.Hosting != HostingPublic {
		t.Fatalf("public: %+v, %v", p.Hosting, err)
	}
	if c.ConfigDir != "/c" || c.Port != 9443 || c.AdvertiseIP != "192.168.1.5" || c.MaxTranscodes != 4 || c.BuiltinTMDBKey != "abc" || c.OpenSubtitlesKey != "osk" || !c.ACMEStaging {
		t.Fatalf("%+v", c)
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"YOMI_HOSTING":                        {"YOMI_HOSTING": "vps"},
		"YOMI_HOSTING with YOMI_ADVERTISE_IP": {"YOMI_HOSTING": "public", "YOMI_ADVERTISE_IP": "192.168.1.10"},
		"YOMI_PORT":                           {"YOMI_PORT": "abc"},
		"YOMI_ADVERTISE_IP":                   {"YOMI_ADVERTISE_IP": "8.8.8.8"},
		"YOMI_CUSTOM_URL":                     {"YOMI_CUSTOM_URL": "http://tv.example.com"},
		"YOMI_MAX_TRANSCODES":                 {"YOMI_MAX_TRANSCODES": "0"},
	}
	for name, m := range cases {
		_, err := Load(env(m))
		if err == nil {
			t.Errorf("%s: expected an error", name)
			continue
		}
		if k := strings.Fields(name)[0]; strings.HasPrefix(k, "YOMI_") && !strings.Contains(err.Error(), k) {
			t.Errorf("%s: error does not name the variable: %v", name, err)
		}
		if name == "YOMI_HOSTING with YOMI_ADVERTISE_IP" && !(strings.Contains(err.Error(), "YOMI_HOSTING") && strings.Contains(err.Error(), "YOMI_ADVERTISE_IP")) {
			t.Errorf("%s: error must name both variables: %v", name, err)
		}
	}
}

func TestACMEStagingOnlyWith1(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "yes": false, "1": true, " 1 ": true} {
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
		t.Fatalf("AdminHosts = %q, want %q", c.AdminHosts, want)
	}
	for _, bad := range []string{"tower:8096", "http://tower", "a b", "tower/x"} {
		if _, err := Load(env(map[string]string{"YOMI_ADMIN_HOSTS": bad})); err == nil || !strings.Contains(err.Error(), "YOMI_ADMIN_HOSTS") {
			t.Errorf("YOMI_ADMIN_HOSTS=%q: err = %v, want an error about YOMI_ADMIN_HOSTS", bad, err)
		}
	}
}

func TestTrustedProxies(t *testing.T) {
	c, err := Load(env(map[string]string{"YOMI_TRUSTED_PROXIES": " 172.18.0.0/16, 10.0.0.7 ,fd00::1, 192.168.1.77/24,,"}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range c.TrustedProxies {
		got = append(got, p.String())
	}
	if want := []string{"172.18.0.0/16", "10.0.0.7/32", "fd00::1/128", "192.168.1.0/24"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TrustedProxies = %q, want %q", got, want)
	}
	for _, bad := range []string{"proxy.local", "10.0.0.0/33", "10.0.0.1:80"} {
		if _, err := Load(env(map[string]string{"YOMI_TRUSTED_PROXIES": bad})); err == nil || !strings.Contains(err.Error(), "YOMI_TRUSTED_PROXIES") {
			t.Errorf("YOMI_TRUSTED_PROXIES=%q: err = %v, want an error about YOMI_TRUSTED_PROXIES", bad, err)
		}
	}
}

func TestConnectURL(t *testing.T) {
	for _, ok := range []string{"https://connect.example.com", "http://localhost:8080", "http://127.0.0.1:9", "http://[::1]:9"} {
		if c, err := Load(env(map[string]string{"YOMI_CONNECT_URL": ok})); err != nil || c.ConnectURL != ok {
			t.Errorf("YOMI_CONNECT_URL=%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://connect.example.com", "connect.example.com", "https://u:p@connect.example.com", "ftp://x"} {
		if _, err := Load(env(map[string]string{"YOMI_CONNECT_URL": bad})); err == nil || !strings.Contains(err.Error(), "YOMI_CONNECT_URL") {
			t.Errorf("YOMI_CONNECT_URL=%q: err = %v, want an error about YOMI_CONNECT_URL", bad, err)
		}
	}
}

func TestPort(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || c.Port != 8098 {
		t.Fatalf("default: %d, %v", c.Port, err)
	}
	c, err = Load(env(map[string]string{"YOMI_PORT": "9000"}))
	if err != nil || c.Port != 9000 {
		t.Fatalf("YOMI_PORT=9000: %d, %v", c.Port, err)
	}
	for _, v := range []string{"0", "70000"} {
		if _, err := Load(env(map[string]string{"YOMI_PORT": v})); err == nil || !strings.Contains(err.Error(), "YOMI_PORT") {
			t.Errorf("YOMI_PORT=%s: want an error naming YOMI_PORT, got %v", v, err)
		}
	}
	// The two old variables are gone: they no longer do anything.
	c, err = Load(env(map[string]string{"YOMI_HTTPS_PORT": "9443", "YOMI_HTTP_PORT": "9097"}))
	if err != nil || c.Port != 8098 {
		t.Fatalf("old variables: %d, %v", c.Port, err)
	}
}

// stubDockerenv fakes whether /.dockerenv exists.
func stubDockerenv(t *testing.T, exists bool) {
	t.Helper()
	old := fileExists
	fileExists = func(p string) bool { return exists && p == "/.dockerenv" }
	t.Cleanup(func() { fileExists = old })
}

func TestInstallFromEnv(t *testing.T) {
	stubDockerenv(t, false)
	for _, v := range []string{"unraid", "docker", "synology", "linux"} {
		c, err := Load(env(map[string]string{"YOMI_INSTALL": v}))
		if err != nil || c.Install != v {
			t.Errorf("%s: got %q, %v", v, c.Install, err)
		}
	}
}

func TestInstallInvalid(t *testing.T) {
	_, err := Load(env(map[string]string{"YOMI_INSTALL": "foo"}))
	if err == nil || !strings.Contains(err.Error(), "YOMI_INSTALL") {
		t.Fatalf("err %v", err)
	}
}

func TestInstallDetect(t *testing.T) {
	stubDockerenv(t, true)
	if c, err := Load(env(nil)); err != nil || c.Install != "docker" {
		t.Fatalf("with dockerenv: %q, %v", c.Install, err)
	}
	stubDockerenv(t, false)
	if c, err := Load(env(nil)); err != nil || c.Install != "linux" {
		t.Fatalf("without: %q, %v", c.Install, err)
	}
}

func TestRenamedEnvFallsBack(t *testing.T) {
	renamed["YOMI_OLD"] = "YOMI_PORT"
	t.Cleanup(func() { delete(renamed, "YOMI_OLD") })
	c, err := Load(env(map[string]string{"YOMI_OLD": "9000"}))
	if err != nil || c.Port != 9000 || !reflect.DeepEqual(c.Deprecated, []string{"YOMI_OLD"}) {
		t.Fatalf("port %d deprecated %v err %v", c.Port, c.Deprecated, err)
	}
	// The new name wins and nothing is deprecated.
	c, err = Load(env(map[string]string{"YOMI_OLD": "9000", "YOMI_PORT": "9001"}))
	if err != nil || c.Port != 9001 || len(c.Deprecated) != 0 {
		t.Fatalf("port %d deprecated %v err %v", c.Port, c.Deprecated, err)
	}
}

func TestUpdateURLDefault(t *testing.T) {
	c, _ := Load(env(nil))
	if c.UpdateURL != "https://yomi.watch/versions.json" {
		t.Fatal(c.UpdateURL)
	}
	c, _ = Load(env(map[string]string{"YOMI_UPDATE_URL": "http://localhost:1/v.json"}))
	if c.UpdateURL != "http://localhost:1/v.json" {
		t.Fatal(c.UpdateURL)
	}
}
