// Package config reads the Yomi Server configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-connect-sdk-go/client"
	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
)

const customURLZone = "yomi.direct"

// Values of YOMI_HOSTING.
const (
	HostingAuto   = "auto"   // detect from the default-route interface
	HostingHome   = "home"   // behind a router with a LAN address
	HostingPublic = "public" // on a server with a public address (VPS)
)

// Values of YOMI_INSTALL: how this server was installed.
const (
	InstallUnraid   = "unraid"
	InstallDocker   = "docker"
	InstallSynology = "synology"
	InstallLinux    = "linux"
)

// renamed maps an old environment variable name to its new name. Rule: when
// a variable is renamed, keep the old name working for at least 12 months;
// Load uses the old value while the new name is unset and lists the old name
// in Config.Deprecated so the server can log a warning. Empty today.
var renamed = map[string]string{}

// fileExists reports whether a file exists; a variable so tests can fake
// the /.dockerenv probe.
var fileExists = func(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Config holds all settings from the environment.
type Config struct {
	ConfigDir, MediaDir, TranscodeDir string
	Port                              int // YOMI_PORT: admin screen, web app and TV API
	AdvertiseIP                       string
	Hosting                           string // YOMI_HOSTING: auto, home or public
	CustomURL                         string
	ConnectURL                        string
	FFmpeg, FFprobe                   string
	MaxTranscodes                     int
	BuiltinTMDBKey                    string
	OpenSubtitlesKey                  string   // YOMI_OPENSUBTITLES_API_KEY
	ACMEStaging                       bool     // YOMI_ACME_STAGING=1: Let's Encrypt staging
	AdminHosts                        []string // YOMI_ADMIN_HOSTS: extra hostnames for the admin API
	// TrustedProxies (YOMI_TRUSTED_PROXIES): reverse proxies whose
	// X-Forwarded-For is believed, as networks (a bare address is a /32 or
	// /128). Empty: X-Forwarded-For only counts as before (TV API behind
	// the custom URL).
	TrustedProxies []netip.Prefix
	Install        string   // YOMI_INSTALL: unraid, docker, synology or linux
	UpdateURL      string   // YOMI_UPDATE_URL: where versions.json is fetched
	Deprecated     []string // old names of renamed variables that are in use
}

// Load reads the configuration via getenv and validates it.
func Load(getenv func(string) string) (Config, error) {
	var c Config
	str := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		for old, nw := range renamed {
			if nw != k {
				continue
			}
			if v := strings.TrimSpace(getenv(old)); v != "" {
				c.Deprecated = append(c.Deprecated, old)
				return v
			}
		}
		return def
	}
	c.ConfigDir = str("YOMI_CONFIG_DIR", "/config")
	c.MediaDir = str("YOMI_MEDIA_DIR", "/media")
	c.TranscodeDir = str("YOMI_TRANSCODE_DIR", "/transcode")
	c.ConnectURL = str("YOMI_CONNECT_URL", "https://connect.yomi.watch")
	// The Connect client refuses every call to a URL that is not https
	// (http only for localhost); say so at start rather than in every call.
	if err := client.New(c.ConnectURL, nil, "").Err(); err != nil {
		return Config{}, fmt.Errorf("YOMI_CONNECT_URL must be an https URL (http only for localhost), without user, query or fragment (got %q)", c.ConnectURL)
	}
	c.UpdateURL = str("YOMI_UPDATE_URL", "https://yomi.watch/versions.json")
	detected := InstallLinux
	if fileExists("/.dockerenv") {
		detected = InstallDocker
	}
	c.Install = strings.ToLower(str("YOMI_INSTALL", detected))
	switch c.Install {
	case InstallUnraid, InstallDocker, InstallSynology, InstallLinux:
	default:
		return Config{}, fmt.Errorf("YOMI_INSTALL must be unraid, docker, synology or linux (got %q)", str("YOMI_INSTALL", ""))
	}
	c.FFmpeg = str("YOMI_FFMPEG", "ffmpeg")
	c.FFprobe = str("YOMI_FFPROBE", "ffprobe")
	c.BuiltinTMDBKey = str("YOMI_TMDB_KEY", "")
	c.OpenSubtitlesKey = str("YOMI_OPENSUBTITLES_API_KEY", "")
	c.ACMEStaging = str("YOMI_ACME_STAGING", "") == "1"

	num := func(k string, def, min, max int) (int, error) {
		s := str(k, "")
		if s == "" {
			return def, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < min || n > max {
			return 0, fmt.Errorf("%s must be a number between %d and %d (got %q)", k, min, max, s)
		}
		return n, nil
	}
	var err error
	if c.Port, err = num("YOMI_PORT", 8098, 1, 65535); err != nil {
		return Config{}, err
	}
	if c.MaxTranscodes, err = num("YOMI_MAX_TRANSCODES", 2, 1, 1<<20); err != nil {
		return Config{}, err
	}
	if ip := str("YOMI_ADVERTISE_IP", ""); ip != "" {
		if !protocol.ValidPrivateIPv4(ip) {
			return Config{}, fmt.Errorf("YOMI_ADVERTISE_IP must be a private IPv4 address (got %q)", ip)
		}
		c.AdvertiseIP = ip
	}
	c.Hosting = strings.ToLower(str("YOMI_HOSTING", HostingAuto))
	switch c.Hosting {
	case HostingAuto, HostingHome, HostingPublic:
	default:
		return Config{}, fmt.Errorf("YOMI_HOSTING must be auto, home or public (got %q)", str("YOMI_HOSTING", ""))
	}
	if c.Hosting == HostingPublic && c.AdvertiseIP != "" {
		return Config{}, errors.New("YOMI_ADVERTISE_IP cannot be combined with YOMI_HOSTING=public")
	}
	if u := str("YOMI_CUSTOM_URL", ""); u != "" {
		if err := protocol.ValidCustomURL(u, customURLZone); err != nil {
			return Config{}, fmt.Errorf("YOMI_CUSTOM_URL is invalid: %v", err)
		}
		c.CustomURL = u
	}
	for _, h := range strings.Split(str("YOMI_ADMIN_HOSTS", ""), ",") {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if strings.ContainsAny(h, ":/ \t@") {
			return Config{}, fmt.Errorf("YOMI_ADMIN_HOSTS must contain comma-separated hostnames without port or scheme (got %q)", h)
		}
		c.AdminHosts = append(c.AdminHosts, h)
	}
	for _, p := range strings.Split(str("YOMI_TRUSTED_PROXIES", ""), ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		pfx, err := parsePrefix(p)
		if err != nil {
			return Config{}, fmt.Errorf("YOMI_TRUSTED_PROXIES must contain comma-separated IP addresses or networks such as 172.18.0.0/16 (got %q)", p)
		}
		c.TrustedProxies = append(c.TrustedProxies, pfx)
	}
	return c, nil
}

// parsePrefix reads a network ("10.0.0.0/8") or a single address.
func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// Renamed returns the new name of a renamed variable ("" if old is not one).
func Renamed(old string) string { return renamed[old] }
