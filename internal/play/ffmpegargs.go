package play

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/hw"
)

const (
	keyframeExpr = "expr:gte(t,n_forced*4)"
	// copyDurations gives a copied video packet the time to the next one as
	// its duration. MKV files often store a longer one (83 ms for a 23.976
	// frame before a keyframe); the fMP4 muxer starts the next segment where
	// that duration ends, so its keyframe came out a frame late, on another
	// frame's time, and players dropped a frame at every segment. pts and dts
	// must be given: with duration alone setts sets pts to dts.
	copyDurations = "setts=pts=PTS:dts=DTS:duration=if(gt(NEXT_DTS\\,DTS)\\,NEXT_DTS-DTS\\,DURATION)"
	// TonemapCPUChain converts HDR (PQ/HLG) to SDR bt709 in software (needs
	// ffmpeg's zscale filter).
	TonemapCPUChain = "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"
	tonemapVAAPI    = "tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709"
	tonemapQSV      = "vpp_qsv=tonemap=1:format=nv12"
)

// BuildArgs builds the ffmpeg arguments for an fMP4 HLS stream in outDir.
// "vtt" subtitles are not handled here; they are extracted separately.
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
		if !transcode {
			// A copied video starts on the keyframe before -ss; converted
			// audio would start exactly at -ss, up to a GOP later. hls.js
			// closes that gap by pulling the audio forward, so it ran seconds
			// ahead for the whole session. Let the audio start at the
			// keyframe too.
			a = append(a, "-noaccurate_seek")
		}
		a = append(a, "-ss", strconv.FormatFloat(math.Round(startS*1000)/1000, 'f', -1, 64))
	}
	// Read no faster than 2x realtime (after a first minute in one go): this
	// keeps the session folder from growing to the whole film in minutes.
	// Requires ffmpeg >= 6.1.
	a = append(a, "-readrate", "2", "-readrate_initial_burst", "60", "-i", path)

	// Video input and filters. When burning in, scaling/tone mapping happens
	// first and only then is the subtitle overlaid, so it is not treated as PQ.
	burnIn := transcode && d.Subtitle == "burnIn" && d.SubtitleIndex >= 0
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

	// Video encoder.
	hevcOut := false
	if !transcode {
		a = append(a, "-c:v", "copy", "-bsf:v", copyDurations)
		hevcOut = d.SourceVideoCodec == "hevc"
	} else {
		hevc := d.VideoCodec == "hevc"
		bitrate := "8M"
		if d.SourceWidth > 1920 {
			bitrate = "20M"
		}
		// A limited session (C5) gets the step's bitrate as target and cap;
		// HEVC keeps the same numbers. Unlimited stays as it was.
		var capArgs []string
		if d.VideoKbps > 0 {
			k := strconv.Itoa(d.VideoKbps)
			bitrate = k + "k"
			capArgs = []string{"-maxrate", k + "k", "-bufsize", strconv.Itoa(2*d.VideoKbps) + "k"}
		}
		switch hwInfo.Kind {
		case "vaapi", "qsv":
			enc := "h264_" + hwInfo.Kind
			if hevc {
				enc = "hevc_" + hwInfo.Kind
			}
			a = append(a, "-c:v", enc, "-b:v", bitrate)
			a = append(a, capArgs...)
			if hwInfo.Kind == "qsv" {
				a = append(a, "-forced_idr", "1")
			}
			hevcOut = hevc
		case "nvenc":
			enc := "h264_nvenc"
			if hevc {
				enc = "hevc_nvenc"
			}
			a = append(a, "-c:v", enc, "-preset", "p4", "-b:v", bitrate)
			a = append(a, capArgs...)
			a = append(a, "-forced-idr", "1")
			hevcOut = hevc
		default:
			// Software: always H.264 (HEVC in software is too slow).
			crf := "21"
			if d.VideoKbps > 0 {
				crf = "23"
			}
			a = append(a, "-c:v", "libx264", "-preset", "veryfast", "-crf", crf)
			a = append(a, capArgs...)
		}
		a = append(a, "-force_key_frames", keyframeExpr)
	}
	if hevcOut {
		a = append(a, "-tag:v", "hvc1")
	}

	// Audio encoder.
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
			if d.SourceAudioCodec == "aac" {
				// AAC from MPEG-TS has ADTS headers, which fMP4 does not
				// take; for other AAC the filter changes nothing.
				a = append(a, "-bsf:a", "aac_adtstoasc")
			}
		}
	}

	return append(a,
		"-f", "hls", "-hls_time", "4", "-hls_segment_type", "fmp4", "-hls_playlist_type", "event",
		"-hls_flags", "temp_file", // write the playlist atomically
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", filepath.Join(outDir, "seg%d.m4s"),
		filepath.Join(outDir, "index.m3u8"))
}

// videoFilter returns the filter chain for a video transcode in two parts:
// pre (scaling in software, tone mapping in software) and post (pixel
// format, upload to the hardware and possibly tone mapping on the
// hardware). A subtitle is burned in between the two; a limited burn-in
// scales at the start of post instead of in pre.
func videoFilter(d Decision, hwInfo hw.Hardware, burnIn bool) (pre, post string) {
	var p, q []string
	hdr := d.SourceHDR != ""
	hwKind := hwInfo.Kind == "vaapi" || hwInfo.Kind == "qsv"
	// tonemap_vaapi/vpp_qsv are aimed at PQ; HLG and burn-in go through the CPU.
	hwTonemap := hdr && hwKind && hwInfo.Tonemap && !burnIn && d.SourceHDR != "hlg"
	if d.VideoKbps > 0 {
		// Limited (C5): scale into the step's box for every encoder kind,
		// in software (before hwupload). Only when the source is larger than
		// the box, so it never upscales. With burn-in the scale comes after
		// the overlay: overlay does not resize the subtitle, whose canvas is
		// the source size, so overlaying on a scaled frame would clip it.
		if d.BoxWidth > 0 && d.BoxHeight > 0 && (d.SourceWidth > d.BoxWidth || d.SourceHeight > d.BoxHeight) {
			sc := "scale=w=" + strconv.Itoa(d.BoxWidth) + ":h=" + strconv.Itoa(d.BoxHeight) +
				":force_original_aspect_ratio=decrease:force_divisible_by=2"
			if burnIn {
				q = append(q, sc)
			} else {
				p = append(p, sc)
			}
		}
	} else if !hwKind && hwInfo.Kind != "nvenc" && d.SourceWidth > 1920 {
		p = append(p, "scale=1920:-2")
	}
	if hdr && !hwTonemap {
		p = append(p, TonemapCPUChain)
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
		if !hdr { // the tone mapping chain already ends in yuv420p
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
