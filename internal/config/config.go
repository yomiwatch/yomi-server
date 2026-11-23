// Package config reads the Yomi Server configuration from environment variables.
package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-connect/protocol"
)

const customURLZone = "s.yomi.watch"

// Config holds all settings from the environment.
type Config struct {
	ConfigDir, MediaDir, TranscodeDir string
	HTTPSPort, HTTPPort               int
	AdvertiseIP                       string
	CustomURL                         string
	ConnectURL                        string
	FFmpeg, FFprobe                   string
	MaxTranscodes                     int
	BuiltinTMDBKey                    string
	ACMEStaging                       bool     // YOMI_ACME_STAGING=1: Let's Encrypt staging
	AdminHosts                        []string // YOMI_ADMIN_HOSTS: extra hostnames for the admin API
}

// Load reads the configuration via getenv and validates it.
func Load(getenv func(string) string) (Config, error) {
	str := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	var c Config
	c.ConfigDir = str("YOMI_CONFIG_DIR", "/config")
	c.MediaDir = str("YOMI_MEDIA_DIR", "/media")
	c.TranscodeDir = str("YOMI_TRANSCODE_DIR", "/transcode")
	c.ConnectURL = str("YOMI_CONNECT_URL", "https://connect.yomi.watch")
	c.FFmpeg = str("YOMI_FFMPEG", "ffmpeg")
	c.FFprobe = str("YOMI_FFPROBE", "ffprobe")
	c.BuiltinTMDBKey = str("YOMI_TMDB_KEY", "")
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
	if c.HTTPSPort, err = num("YOMI_HTTPS_PORT", 8098, 1, 65535); err != nil {
		return Config{}, err
	}
	if c.HTTPPort, err = num("YOMI_HTTP_PORT", 8097, 1, 65535); err != nil {
		return Config{}, err
	}
	if c.HTTPSPort == c.HTTPPort {
		return Config{}, fmt.Errorf("YOMI_HTTPS_PORT and YOMI_HTTP_PORT must not be the same port (%d)", c.HTTPPort)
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
	return c, nil
}
