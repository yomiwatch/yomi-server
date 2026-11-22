// Package probe zet ffprobe-uitvoer om in een getypte beschrijving van de
// video-, audio- en ondertitelsporen van een bestand.
package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Video struct {
	Codec, Profile                 string
	Level, Width, Height, BitDepth int
	FPS                            float64
	HDR                            string // "", "hdr10", "hlg", "dv", "dv-hdr10"
}

type Audio struct {
	Index                           int
	Codec, Profile, Language, Title string
	Channels                        int
	Default                         bool
}

type Subtitle struct {
	Index                  int
	Codec, Language, Title string
	Image, Default, Forced bool
}

type Info struct {
	Container string
	DurationS float64
	BitRate   int
	Video     Video
	Audio     []Audio
	Subtitles []Subtitle
}

type rawStream struct {
	Index            int               `json:"index"`
	CodecName        string            `json:"codec_name"`
	Profile          string            `json:"profile"`
	CodecType        string            `json:"codec_type"`
	Width            int               `json:"width"`
	Height           int               `json:"height"`
	PixFmt           string            `json:"pix_fmt"`
	Level            int               `json:"level"`
	ColorTransfer    string            `json:"color_transfer"`
	BitsPerRawSample string            `json:"bits_per_raw_sample"`
	AvgFrameRate     string            `json:"avg_frame_rate"`
	Channels         int               `json:"channels"`
	Disposition      map[string]int    `json:"disposition"`
	Tags             map[string]string `json:"tags"`
	SideData         []map[string]any  `json:"side_data_list"`
}

type rawOutput struct {
	Streams []rawStream `json:"streams"`
	Format  struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
}

var imageSubs = map[string]bool{"hdmv_pgs_subtitle": true, "dvd_subtitle": true, "dvb_subtitle": true, "xsub": true}

// Parse leest de JSON van `ffprobe -print_format json -show_format -show_streams`.
func Parse(ffprobeJSON []byte) (Info, error) {
	var raw rawOutput
	if err := json.Unmarshal(ffprobeJSON, &raw); err != nil {
		return Info{}, fmt.Errorf("ffprobe-uitvoer ongeldig: %w", err)
	}
	info := Info{Container: raw.Format.FormatName}
	info.DurationS, _ = strconv.ParseFloat(raw.Format.Duration, 64)
	info.BitRate, _ = strconv.Atoi(raw.Format.BitRate)

	haveVideo := false
	for _, s := range raw.Streams {
		switch s.CodecType {
		case "video":
			if haveVideo || s.Disposition["attached_pic"] != 0 {
				continue
			}
			haveVideo = true
			info.Video = parseVideo(s)
		case "audio":
			info.Audio = append(info.Audio, Audio{
				Index: s.Index, Codec: strings.ToLower(s.CodecName), Profile: s.Profile,
				Language: language(s), Title: s.Tags["title"], Channels: s.Channels,
				Default: s.Disposition["default"] != 0,
			})
		case "subtitle":
			codec := strings.ToLower(s.CodecName)
			info.Subtitles = append(info.Subtitles, Subtitle{
				Index: s.Index, Codec: codec, Language: language(s), Title: s.Tags["title"],
				Image: imageSubs[codec], Default: s.Disposition["default"] != 0,
				Forced: s.Disposition["forced"] != 0,
			})
		}
	}
	return info, nil
}

func language(s rawStream) string {
	l := strings.ToLower(strings.TrimSpace(s.Tags["language"]))
	if l == "und" {
		return ""
	}
	return l
}

func parseVideo(s rawStream) Video {
	v := Video{
		Codec: strings.ToLower(s.CodecName), Profile: s.Profile, Level: s.Level,
		Width: s.Width, Height: s.Height, FPS: parseRate(s.AvgFrameRate),
	}
	v.BitDepth, _ = strconv.Atoi(s.BitsPerRawSample)
	if v.BitDepth == 0 {
		v.BitDepth = depthFromPixFmt(s.PixFmt)
	}
	for _, sd := range s.SideData {
		if t, _ := sd["side_data_type"].(string); t == "DOVI configuration record" {
			v.HDR = "dv"
			if id, ok := sd["dv_bl_signal_compatibility_id"].(float64); ok && id == 1 {
				v.HDR = "dv-hdr10"
			}
			return v
		}
	}
	switch s.ColorTransfer {
	case "smpte2084":
		v.HDR = "hdr10"
	case "arib-std-b67":
		v.HDR = "hlg"
	}
	return v
}

func parseRate(r string) float64 {
	num, den, ok := strings.Cut(r, "/")
	if !ok {
		f, _ := strconv.ParseFloat(r, 64)
		return f
	}
	n, err1 := strconv.ParseFloat(num, 64)
	d, err2 := strconv.ParseFloat(den, 64)
	if err1 != nil || err2 != nil || d == 0 {
		return 0
	}
	return n / d
}

// depthFromPixFmt leidt de bitdiepte af uit bv. "yuv420p10le" (10); zonder
// diepte-achtervoegsel is het 8 bit.
func depthFromPixFmt(p string) int {
	if p == "" {
		return 0
	}
	p = strings.TrimSuffix(strings.TrimSuffix(p, "le"), "be")
	i := len(p)
	for i > 0 && p[i-1] >= '0' && p[i-1] <= '9' {
		i--
	}
	if i < len(p) && i > 0 && p[i-1] == 'p' {
		if n, err := strconv.Atoi(p[i:]); err == nil && n >= 9 && n <= 16 {
			return n
		}
	}
	return 8
}

var timeout = 30 * time.Second

// Run voert ffprobe uit (time-out 30 s) en geeft de ontleedde info plus de ruwe JSON terug.
func Run(ctx context.Context, ffprobe, path string) (Info, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Info{}, nil, fmt.Errorf("ffprobe: time-out na %s: %w", timeout, ctx.Err())
		}
		return Info{}, nil, fmt.Errorf("ffprobe mislukt: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	info, err := Parse(stdout.Bytes())
	if err != nil {
		return Info{}, nil, err
	}
	return info, stdout.Bytes(), nil
}
