package play

import (
	"slices"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/hw"
)

const (
	tonemapCPU = "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"
	keyframes  = "expr:gte(t,n_forced*4)"
)

func hlsOut(dir string) []string {
	return []string{"-f", "hls", "-hls_time", "4", "-hls_segment_type", "fmp4", "-hls_playlist_type", "event",
		"-hls_flags", "temp_file", "-hls_fmp4_init_filename", "init.mp4", "-hls_segment_filename", dir + "/seg%d.m4s", dir + "/index.m3u8"}
}

func args(parts ...[]string) []string { return slices.Concat(parts...) }

func TestBuildArgs(t *testing.T) {
	cpu := hw.Hardware{Kind: "cpu"}
	vaapi := hw.Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true, HEVC: true, Tonemap: true}
	pre := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}
	out := hlsOut("/t/s")

	tests := []struct {
		name   string
		d      Decision
		startS float64
		hw     hw.Hardware
		want   []string
	}{
		{"remux h264 aac",
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 1920},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-c:v", "copy", "-bsf:v", copyDurations, "-c:a", "copy"}, out)},
		{"copied aac gets aac_adtstoasc (ADTS from MPEG-TS cannot go into fMP4 as is)",
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 1920, SourceAudioCodec: "aac"},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-c:v", "copy", "-bsf:v", copyDurations, "-c:a", "copy", "-bsf:a", "aac_adtstoasc"}, out)},
		{"hevc copy + eac3",
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 2, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 3840},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:2", "-c:v", "copy", "-bsf:v", copyDurations, "-tag:v", "hvc1", "-c:a", "eac3", "-b:a", "640k", "-ac", "6"}, out)},
		// A copied video can only start on a keyframe. Without
		// -noaccurate_seek the converted audio starts exactly at -ss, up to a
		// GOP later than the video; hls.js closes that gap by pulling the
		// audio forward, so it runs seconds ahead for the whole session.
		{"remux with -ss seeks audio to the video keyframe (A/V sync)",
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 1920},
			600.5, cpu,
			args(pre, []string{"-noaccurate_seek", "-ss", "600.5", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-c:v", "copy", "-bsf:v", copyDurations, "-c:a", "aac", "-b:a", "192k", "-ac", "2"}, out)},
		{"video h264 libx264 with -ss",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1920},
			12.3456, cpu,
			args(pre, []string{"-ss", "12.346", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-vf", "format=yuv420p",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-force_key_frames", keyframes,
				"-c:a", "aac", "-b:a", "192k", "-ac", "2"}, out)},
		{"cpu 4k is scaled",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 3840},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-vf", "scale=1920:-2,format=yuv420p",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"vaapi hevc",
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 3840},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-vf", "format=nv12,hwupload",
				"-c:v", "hevc_vaapi", "-b:v", "20M", "-force_key_frames", keyframes, "-tag:v", "hvc1", "-c:a", "copy"}, out)},
		{"vaapi hdr tone mapping on hardware",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 1920},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "format=p010,hwupload,tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709",
				"-c:v", "h264_vaapi", "-b:v", "8M", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"qsv h264",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1920},
			0, hw.Hardware{Kind: "qsv", Device: "/dev/dri/renderD128", H264: true},
			args(pre, []string{"-init_hw_device", "qsv=hw", "-filter_hw_device", "hw", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "format=nv12,hwupload=extra_hw_frames=64",
				"-c:v", "h264_qsv", "-b:v", "8M", "-forced_idr", "1", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"nvenc hevc",
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1920},
			0, hw.Hardware{Kind: "nvenc", H264: true, HEVC: true},
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-vf", "format=yuv420p",
				"-c:v", "hevc_nvenc", "-preset", "p4", "-b:v", "8M", "-forced-idr", "1", "-force_key_frames", keyframes, "-tag:v", "hvc1", "-c:a", "copy"}, out)},
		{"burnIn",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "burnIn", SubtitleIndex: 3, SourceVideoCodec: "h264", SourceWidth: 1920},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-filter_complex", "[0:V:0][0:3]overlay,format=yuv420p[v]", "-map", "[v]", "-map", "0:1",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"hdr to sdr on cpu",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 1920},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-vf", tonemapCPU,
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"vaapi hlg -> cpu-tonemap",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "hevc", SourceHDR: "hlg", SourceWidth: 1920},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", tonemapCPU + ",format=nv12,hwupload",
				"-c:v", "h264_vaapi", "-b:v", "8M", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"hdr + burn-in on cpu",
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "burnIn", SubtitleIndex: 3, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 3840},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-filter_complex", "[0:V:0]scale=1920:-2," + tonemapCPU + "[b];[b][0:3]overlay[v]", "-map", "[v]", "-map", "0:1",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"hdr + burn-in on vaapi: cpu tone mapping before overlay",
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "burnIn", SubtitleIndex: 3, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 3840},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-filter_complex", "[0:V:0]" + tonemapCPU + "[b];[b][0:3]overlay,format=nv12,hwupload[v]", "-map", "[v]", "-map", "0:1",
				"-c:v", "hevc_vaapi", "-b:v", "20M", "-force_key_frames", keyframes, "-tag:v", "hvc1", "-c:a", "copy"}, out)},
		{"eac3 without channel count",
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 1920},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-c:v", "copy", "-bsf:v", copyDurations, "-c:a", "eac3", "-b:a", "640k"}, out)},
		{"vtt subtitle is not ffmpeg's job + no audio",
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: -1, Subtitle: "vtt", SubtitleIndex: 2, SourceVideoCodec: "h264", SourceWidth: 1280},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-an", "-c:v", "copy", "-bsf:v", copyDurations}, out)},

		// Limited sessions (VideoKbps > 0): scale into the step's box and cap the bitrate.
		{"limited cpu 4k → 720p",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 3840, SourceHeight: 2160},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-maxrate", "4000k", "-bufsize", "8000k", "-force_key_frames", keyframes,
				"-c:a", "aac", "-b:a", "192k", "-ac", "2"}, out)},
		{"limited vaapi hevc 1080p",
			Decision{Method: "video", VideoCodec: "hevc", VideoKbps: 8000, BoxWidth: 1920, BoxHeight: 1080, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 3840, SourceHeight: 2160},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "scale=w=1920:h=1080:force_original_aspect_ratio=decrease:force_divisible_by=2,format=nv12,hwupload",
				"-c:v", "hevc_vaapi", "-b:v", "8000k", "-maxrate", "8000k", "-bufsize", "16000k", "-force_key_frames", keyframes, "-tag:v", "hvc1", "-c:a", "copy"}, out)},
		{"limited vaapi hdr10 hardware tone mapping: scale before hwupload",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 3840, SourceHeight: 2160},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2,format=p010,hwupload,tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709",
				"-c:v", "h264_vaapi", "-b:v", "4000k", "-maxrate", "4000k", "-bufsize", "8000k", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"limited qsv 720p",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1920, SourceHeight: 1080},
			0, hw.Hardware{Kind: "qsv", Device: "/dev/dri/renderD128", H264: true},
			args(pre, []string{"-init_hw_device", "qsv=hw", "-filter_hw_device", "hw", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2,format=nv12,hwupload=extra_hw_frames=64",
				"-c:v", "h264_qsv", "-b:v", "4000k", "-maxrate", "4000k", "-bufsize", "8000k", "-forced_idr", "1", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"limited nvenc hdr10 tone mapped and scaled",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 3840, SourceHeight: 2160},
			0, hw.Hardware{Kind: "nvenc", H264: true, HEVC: true},
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2," + tonemapCPU,
				"-c:v", "h264_nvenc", "-preset", "p4", "-b:v", "4000k", "-maxrate", "4000k", "-bufsize", "8000k", "-forced-idr", "1", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"limited source inside the box is not scaled",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1280, SourceHeight: 720},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1", "-vf", "format=yuv420p",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-maxrate", "4000k", "-bufsize", "8000k", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"limited burn-in on cpu sdr: overlay then scale then format",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "burnIn", SubtitleIndex: 3, SourceVideoCodec: "h264", SourceWidth: 1920, SourceHeight: 1080},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv",
				"-filter_complex", "[0:V:0][0:3]overlay,scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p[v]", "-map", "[v]", "-map", "0:1",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-maxrate", "4000k", "-bufsize", "8000k", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"limited PAL SD: scaled when only the height is over the box",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 1800, BoxWidth: 854, BoxHeight: 480, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 720, SourceHeight: 576},
			0, cpu,
			args(pre, []string{"-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv", "-map", "0:V:0", "-map", "0:1",
				"-vf", "scale=w=854:h=480:force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-maxrate", "1800k", "-bufsize", "3600k", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
		{"limited burn-in: tone map, overlay at full size, then scale before hwupload",
			Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "burnIn", SubtitleIndex: 3, SourceVideoCodec: "hevc", SourceHDR: "hdr10", SourceWidth: 3840, SourceHeight: 2160},
			0, vaapi,
			args(pre, []string{"-vaapi_device", "/dev/dri/renderD128", "-readrate", "2", "-readrate_initial_burst", "60", "-i", "/m/a.mkv",
				"-filter_complex", "[0:V:0]" + tonemapCPU + "[b];[b][0:3]overlay,scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2,format=nv12,hwupload[v]", "-map", "[v]", "-map", "0:1",
				"-c:v", "h264_vaapi", "-b:v", "4000k", "-maxrate", "4000k", "-bufsize", "8000k", "-force_key_frames", keyframes, "-c:a", "copy"}, out)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildArgs("/m/a.mkv", tc.d, tc.startS, tc.hw, "/t/s")
			if !slices.Equal(got, tc.want) {
				t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, " "), strings.Join(tc.want, " "))
			}
		})
	}
}
