package play

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/flowan/yomi-server/internal/hw"
)

const (
	keyframeExpr = "expr:gte(t,n_forced*4)"
	// tonemapCPUChain zet HDR (PQ/HLG) in software om naar SDR bt709.
	tonemapCPUChain = "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"
	tonemapVAAPI    = "tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709"
	tonemapQSV      = "vpp_qsv=tonemap=1:format=nv12"
)

// BuildArgs maakt de ffmpeg-argumenten voor een fMP4-HLS-stroom in outDir.
// "vtt"-ondertitels worden hier niet verwerkt; die worden apart geëxtraheerd.
func BuildArgs(path string, d Decision, startS float64, hwInfo hw.Hardware, outDir string) []string {
	a := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}
	transcode := !d.VideoCopy
	if transcode {
		switch hwInfo.Kind {
		case "vaapi":
			a = append(a, "-vaapi_device", hwInfo.Device)
		case "qsv":
			a = append(a, "-init_hw_device", "qsv=hw", "-filter_hw_device", "hw")
		}
	}
	if startS > 0 {
		a = append(a, "-ss", strconv.FormatFloat(math.Round(startS*1000)/1000, 'f', -1, 64))
	}
	// Niet sneller dan 2x realtime lezen (na een eerste minuut in één keer):
	// zo groeit de sessiemap niet in minuten tot de hele film. Vereist ffmpeg ≥ 6.1.
	a = append(a, "-readrate", "2", "-readrate_initial_burst", "60", "-i", path)

	// Video-invoer en filters. Bij inbranden wordt eerst geschaald/getonemapt
	// en daarna pas de ondertitel erop gelegd, zodat die niet als PQ behandeld wordt.
	burnIn := transcode && d.Subtitle == "inbranden" && d.SubtitleIndex >= 0
	var pre, post string
	if transcode {
		pre, post = videoFilter(d, hwInfo, burnIn)
	}
	if burnIn {
		fc := "[0:V:0][0:" + strconv.Itoa(d.SubtitleIndex) + "]overlay"
		if pre != "" {
			fc = "[0:V:0]" + pre + "[b];[b][0:" + strconv.Itoa(d.SubtitleIndex) + "]overlay"
		}
		if post != "" {
			fc += "," + post
		}
		a = append(a, "-filter_complex", fc+"[v]", "-map", "[v]")
	} else {
		a = append(a, "-map", "0:V:0")
	}
	if d.AudioIndex >= 0 {
		a = append(a, "-map", "0:"+strconv.Itoa(d.AudioIndex))
	} else {
		a = append(a, "-an")
	}
	if transcode && !burnIn {
		if chain := joinFilters(pre, post); chain != "" {
			a = append(a, "-vf", chain)
		}
	}

	// Video-encoder.
	hevcOut := false
	if !transcode {
		a = append(a, "-c:v", "copy")
		hevcOut = d.SourceVideoCodec == "hevc"
	} else {
		hevc := d.VideoCodec == "hevc"
		bitrate := "8M"
		if d.SourceWidth > 1920 {
			bitrate = "20M"
		}
		switch hwInfo.Kind {
		case "vaapi", "qsv":
			enc := "h264_" + hwInfo.Kind
			if hevc {
				enc = "hevc_" + hwInfo.Kind
			}
			a = append(a, "-c:v", enc, "-b:v", bitrate)
			if hwInfo.Kind == "qsv" {
				a = append(a, "-forced_idr", "1")
			}
			hevcOut = hevc
		case "nvenc":
			enc := "h264_nvenc"
			if hevc {
				enc = "hevc_nvenc"
			}
			a = append(a, "-c:v", enc, "-preset", "p4", "-b:v", bitrate, "-forced-idr", "1")
			hevcOut = hevc
		default:
			// Software: altijd H.264 (HEVC in software is te traag).
			a = append(a, "-c:v", "libx264", "-preset", "veryfast", "-crf", "21")
		}
		a = append(a, "-force_key_frames", keyframeExpr)
	}
	if hevcOut {
		a = append(a, "-tag:v", "hvc1")
	}

	// Audio-encoder.
	if d.AudioIndex >= 0 {
		switch d.AudioCodec {
		case "eac3":
			a = append(a, "-c:a", "eac3", "-b:a", "640k")
			if d.AudioChannels > 0 {
				a = append(a, "-ac", strconv.Itoa(min(d.AudioChannels, 6)))
			}
		case "aac":
			a = append(a, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
		default:
			a = append(a, "-c:a", "copy")
		}
	}

	return append(a,
		"-f", "hls", "-hls_time", "4", "-hls_segment_type", "fmp4", "-hls_playlist_type", "event",
		"-hls_flags", "temp_file", // playlist atomair schrijven
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", filepath.Join(outDir, "seg%d.m4s"),
		filepath.Join(outDir, "index.m3u8"))
}

// videoFilter geeft de filterketen voor een video-omzetting in twee delen:
// pre (schalen in software, tonemapping in software) en post (pixelformaat,
// upload naar de hardware en eventueel tonemapping op de hardware). Een
// ondertitel wordt tussen beide ingebrand.
func videoFilter(d Decision, hwInfo hw.Hardware, burnIn bool) (pre, post string) {
	var p, q []string
	hdr := d.SourceHDR != ""
	hwKind := hwInfo.Kind == "vaapi" || hwInfo.Kind == "qsv"
	// tonemap_vaapi/vpp_qsv zijn op PQ gericht; HLG en inbranden gaan via de CPU.
	hwTonemap := hdr && hwKind && hwInfo.Tonemap && !burnIn && d.SourceHDR != "hlg"
	if !hwKind && hwInfo.Kind != "nvenc" && d.SourceWidth > 1920 {
		p = append(p, "scale=1920:-2")
	}
	if hdr && !hwTonemap {
		p = append(p, tonemapCPUChain)
	}
	switch hwInfo.Kind {
	case "vaapi":
		if hwTonemap {
			q = append(q, "format=p010,hwupload", tonemapVAAPI)
		} else {
			q = append(q, "format=nv12,hwupload")
		}
	case "qsv":
		if hwTonemap {
			q = append(q, "format=p010,hwupload=extra_hw_frames=64", tonemapQSV)
		} else {
			q = append(q, "format=nv12,hwupload=extra_hw_frames=64")
		}
	default:
		if !hdr { // de tonemap-keten eindigt al op yuv420p
			q = append(q, "format=yuv420p")
		}
	}
	return strings.Join(p, ","), strings.Join(q, ",")
}

func joinFilters(parts ...string) string {
	var f []string
	for _, p := range parts {
		if p != "" {
			f = append(f, p)
		}
	}
	return strings.Join(f, ",")
}
