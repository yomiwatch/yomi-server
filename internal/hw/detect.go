// Package hw detects which hardware video encoder ffmpeg can use.
package hw

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	renderDevice = "/dev/dri/renderD128"
	probeTimeout = 20 * time.Second
	settingsKey  = "hardware"
)

// Hardware describes the chosen encoder and its capabilities.
type Hardware struct {
	Kind    string  `json:"kind"` // "vaapi", "qsv", "nvenc" or "cpu"
	Device  string  `json:"device"`
	H264    bool    `json:"h264"`
	HEVC    bool    `json:"hevc"`
	Tonemap bool    `json:"tonemap"`
	Speed4K float64 `json:"speed4K"` // x realtime, 0 = unknown
}

// Runner runs a command and returns combined stdout/stderr.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Options make Detect testable.
type Options struct {
	// DeviceExists replaces the check whether a device path exists.
	DeviceExists func(path string) bool
}

// DefaultRunner really runs the command (ffmpeg writes progress to stderr).
func DefaultRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

var speedRe = regexp.MustCompile(`speed=\s*(\S+)`)

// parseSpeed returns the last speed= value, or 0 for N/A or when missing.
func parseSpeed(out string) float64 {
	m := speedRe.FindAllStringSubmatch(out, -1)
	if len(m) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(m[len(m)-1][1], "x"), 64)
	if err != nil {
		return 0
	}
	return v
}

type candidate struct {
	kind, h264, hevc string
	device           bool
	initArgs         []string
	tonemap          func(filters string) bool
}

var candidates = []candidate{
	{"vaapi", "h264_vaapi", "hevc_vaapi", true,
		[]string{"-vaapi_device", renderDevice, "-vf", "format=nv12,hwupload"},
		func(f string) bool { return strings.Contains(f, "tonemap_vaapi") }},
	{"qsv", "h264_qsv", "hevc_qsv", true,
		[]string{"-init_hw_device", "qsv=hw", "-filter_hw_device", "hw", "-vf", "format=nv12,hwupload=extra_hw_frames=64"},
		// vpp_qsv can tone map since ffmpeg 6 (jellyfin-ffmpeg 7 in the container).
		func(f string) bool { return strings.Contains(f, "vpp_qsv") }},
	{"nvenc", "h264_nvenc", "hevc_nvenc", false, nil,
		func(f string) bool { return strings.Contains(f, "tonemap_cuda") || strings.Contains(f, "libplacebo") }},
}

// Detect determines the best encoder. Always falls back to cpu; never returns an error.
func Detect(ctx context.Context, ffmpeg string, run Runner, opts ...Options) Hardware {
	exists := fileExists
	if len(opts) > 0 && opts[0].DeviceExists != nil {
		exists = opts[0].DeviceExists
	}
	probe := func(args ...string) ([]byte, error) {
		c, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()
		return run(c, ffmpeg, args...)
	}
	trial := func(init []string, enc string, extra ...string) ([]byte, error) {
		args := []string{"-hide_banner", "-f", "lavfi", "-i", "testsrc2=size=3840x2160:rate=30:duration=2"}
		args = append(args, init...)
		args = append(args, extra...)
		args = append(args, "-c:v", enc, "-f", "null", "-")
		return probe(args...)
	}

	encOut, _ := probe("-hide_banner", "-encoders")
	filOut, _ := probe("-hide_banner", "-filters")
	encoders, filters := string(encOut), string(filOut)

	for _, c := range candidates {
		if !strings.Contains(encoders, c.h264) || (c.device && !exists(renderDevice)) {
			continue
		}
		out, err := trial(c.initArgs, c.h264)
		if err != nil {
			continue
		}
		h := Hardware{Kind: c.kind, H264: true, Speed4K: parseSpeed(string(out)), Tonemap: c.tonemap(filters)}
		if c.device {
			h.Device = renderDevice
		}
		if strings.Contains(encoders, c.hevc) {
			_, herr := trial(c.initArgs, c.hevc)
			h.HEVC = herr == nil
		}
		return h
	}

	h := Hardware{
		Kind:    "cpu",
		H264:    strings.Contains(encoders, "libx264"),
		HEVC:    strings.Contains(encoders, "libx265"),
		Tonemap: strings.Contains(filters, "zscale") && strings.Contains(filters, "tonemap"),
	}
	if h.H264 {
		if out, err := trial(nil, "libx264", "-preset", "veryfast"); err == nil {
			h.Speed4K = parseSpeed(string(out))
		}
	}
	return h
}

// Save stores h as JSON in settings under "hardware".
func Save(ctx context.Context, d *sql.DB, h Hardware) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingsKey, string(b))
	return err
}

// Load reads the stored hardware; ok=false if nothing is stored.
func Load(ctx context.Context, d *sql.DB) (Hardware, bool, error) {
	var v string
	err := d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return Hardware{}, false, nil
	}
	if err != nil {
		return Hardware{}, false, err
	}
	var h Hardware
	if err := json.Unmarshal([]byte(v), &h); err != nil {
		return Hardware{}, false, err
	}
	return h, true, nil
}
