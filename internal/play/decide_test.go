package play

import (
	"slices"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

type decideCase struct {
	name     string
	info     probe.Info
	req      Request
	failures []string
	hw       bool
	want     Decision
	warn     string // expected warning code, "" = none
}

// decideCases is the table of decisions without a bitrate limit; it is
// shared by TestDecide and TestDecideWithoutLimitUnchanged.
func decideCases() []decideCase {
	h264 := probe.Video{Codec: "h264", Profile: "High", Width: 1920, Height: 1080, BitDepth: 8}
	hevc10 := probe.Video{Codec: "hevc", Profile: "Main 10", Width: 3840, Height: 2160, BitDepth: 10, HDR: "hdr10"}
	aac := probe.Audio{Index: 1, Codec: "aac", Channels: 2, Default: true}

	return []decideCase{
		{"h264 aac remux", probe.Info{Video: h264, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"hevc eac3 remux", probe.Info{Video: hevc10, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"hevc main10 hdr10 truehd -> audio eac3", probe.Info{Video: hevc10, Audio: []probe.Audio{{Index: 1, Codec: "truehd", Channels: 8}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"dts-hd ma -> audio", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "dts", Profile: "DTS-HD MA", Channels: 8}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"dts core copy", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "dts", Profile: "DTS", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"av1 -> video h264", probe.Info{Video: probe.Video{Codec: "av1", Width: 1920, BitDepth: 8}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"av1 with hw -> hevc", probe.Info{Video: probe.Video{Codec: "av1", Width: 1920, BitDepth: 8}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, nil, true,
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"pgs burn-in", probe.Info{Video: h264, Audio: []probe.Audio{aac}, Subtitles: []probe.Subtitle{{Index: 2, Codec: "hdmv_pgs_subtitle", Image: true}}},
			Request{AudioIndex: -1, SubtitleIndex: 2}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "burnIn", SubtitleIndex: 2}, ""},
		{"srt vtt", probe.Info{Video: h264, Audio: []probe.Audio{aac}, Subtitles: []probe.Subtitle{{Index: 2, Codec: "subrip"}}},
			Request{AudioIndex: -1, SubtitleIndex: 2}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "vtt", SubtitleIndex: 2}, ""},
		{"unknown subtitle", probe.Info{Video: h264, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: 9}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, WarnSubtitleTrackMissing},
		{"dv without base, no hw -> copy + warning", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "dv"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, WarnDolbyVisionNoHDR10},
		{"dv without base, hw -> video", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "dv"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, nil, true,
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"dv-hdr10 copy", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "dv-hdr10"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"no suitable audio track -> transcode the first", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "truehd", Channels: 8, Default: false}, {Index: 2, Codec: "aac", Channels: 2}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"requested audio track", probe.Info{Video: h264, Audio: []probe.Audio{aac, {Index: 3, Codec: "ac3", Channels: 6}}},
			Request{AudioIndex: 3, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 3, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"stereo truehd -> aac", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "truehd", Channels: 2}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"no audio", probe.Info{Video: h264},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: -1, SubtitleIndex: -1}, ""},
		{"failure hevc-main10-hdr10 -> video", probe.Info{Video: hevc10, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, []string{"hevc-main10-hdr10"}, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, ""},
		{"failure video-hevc -> h264 despite hw", probe.Info{Video: probe.Video{Codec: "av1", Width: 1920}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, []string{"video-hevc"}, true,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"failure audio-eac3 -> aac stereo", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, []string{"audio-eac3"}, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"too wide -> video", probe.Info{Video: probe.Video{Codec: "h264", Width: 7680}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
		{"hlg unsupported -> video", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "hlg"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, ""},
	}
}

func TestDecide(t *testing.T) {
	for _, tc := range decideCases() {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.HWVideo, tc.req.HWHEVC = tc.hw, tc.hw
			got := Decide(tc.info, DefaultCapabilities(), tc.req, tc.failures)
			var codes []string
			for _, w := range got.Warnings {
				if w.Message == "" {
					t.Errorf("warning %q has no message", w.Code)
				}
				codes = append(codes, w.Code)
			}
			if want := []string{tc.warn}; (tc.warn == "" && len(codes) != 0) || (tc.warn != "" && !slices.Equal(codes, want)) {
				t.Errorf("warning codes = %v, want %q", codes, tc.warn)
			}
			got.Warnings = nil
			if got.Method != tc.want.Method || got.VideoCopy != tc.want.VideoCopy || got.VideoCodec != tc.want.VideoCodec ||
				got.AudioIndex != tc.want.AudioIndex || got.AudioCodec != tc.want.AudioCodec || got.AudioChannels != tc.want.AudioChannels ||
				got.Subtitle != tc.want.Subtitle || got.SubtitleIndex != tc.want.SubtitleIndex {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestSignatures(t *testing.T) {
	if s := VideoSignature(probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, HDR: "hdr10"}); s != "hevc-main10-hdr10" {
		t.Errorf("got %q", s)
	}
	if s := VideoSignature(probe.Video{Codec: "h264"}); s != "h264" {
		t.Errorf("got %q", s)
	}
	if s := AudioSignature(probe.Audio{Codec: "eac3"}); s != "audio-eac3" {
		t.Errorf("got %q", s)
	}
	if !slices.Contains(DefaultCapabilities().Audio, "dts") {
		t.Error("dts missing")
	}
}

func TestDecideSourceFields(t *testing.T) {
	info := probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "hdr10"}}
	d := Decide(info, DefaultCapabilities(), Request{AudioIndex: -1, SubtitleIndex: -1}, nil)
	if d.SourceHDR != "hdr10" || d.SourceWidth != 3840 || d.SourceVideoCodec != "hevc" {
		t.Fatalf("got %+v", d)
	}
}

// Hardware with only an H.264 encoder must never get HEVC as target.
func TestDecideHEVCNeedsHWHEVC(t *testing.T) {
	info := probe.Info{Video: probe.Video{Codec: "av1", Width: 1920, BitDepth: 8}, Audio: []probe.Audio{{Index: 1, Codec: "aac", Channels: 2}}}
	caps := DefaultCapabilities()
	if d := Decide(info, caps, Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, nil); d.VideoCodec != "h264" {
		t.Fatalf("without HWHEVC: VideoCodec = %q, want h264", d.VideoCodec)
	}
	if d := Decide(info, caps, Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true, HWHEVC: true}, nil); d.VideoCodec != "hevc" {
		t.Fatalf("with HWHEVC: VideoCodec = %q, want hevc", d.VideoCodec)
	}
	// HWHEVC without HWVideo does not count.
	if d := Decide(info, caps, Request{AudioIndex: -1, SubtitleIndex: -1, HWHEVC: true}, nil); d.VideoCodec != "h264" {
		t.Fatalf("only HWHEVC: VideoCodec = %q, want h264", d.VideoCodec)
	}
}

// Without a limit (MaxKbps 0, the home network) the decision is exactly
// today's: no step, no box, no output height.
func TestDecideWithoutLimitUnchanged(t *testing.T) {
	for _, tc := range decideCases() {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.HWVideo, tc.req.HWHEVC = tc.hw, tc.hw
			tc.req.MaxKbps = 0
			got := Decide(tc.info, DefaultCapabilities(), tc.req, tc.failures)
			if got.VideoKbps != 0 || got.BoxWidth != 0 || got.BoxHeight != 0 || got.OutHeight != 0 {
				t.Errorf("limit fields set without a limit: %+v", got)
			}
			if got.SourceHeight != tc.info.Video.Height {
				t.Errorf("SourceHeight = %d, want %d", got.SourceHeight, tc.info.Video.Height)
			}
			if got.Method != tc.want.Method || got.VideoCopy != tc.want.VideoCopy || got.VideoCodec != tc.want.VideoCodec ||
				got.AudioIndex != tc.want.AudioIndex || got.AudioCodec != tc.want.AudioCodec || got.AudioChannels != tc.want.AudioChannels ||
				got.Subtitle != tc.want.Subtitle || got.SubtitleIndex != tc.want.SubtitleIndex {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
			var codes []string
			for _, w := range got.Warnings {
				codes = append(codes, w.Code)
			}
			if (tc.warn == "" && len(codes) != 0) || (tc.warn != "" && !slices.Equal(codes, []string{tc.warn})) {
				t.Errorf("warning codes = %v, want %q", codes, tc.warn)
			}
		})
	}
}

func TestDecideExternalSubtitle(t *testing.T) {
	info := probe.Info{Video: probe.Video{Codec: "h264"}, Audio: []probe.Audio{{Index: 1, Codec: "aac", Channels: 2}}}
	d := Decide(info, Capabilities{}, Request{AudioIndex: -1, SubtitleIndex: 1007, ExternalSubtitles: []int{1007}}, nil)
	if d.Subtitle != "vtt" || d.SubtitleIndex != 1007 || len(d.Warnings) != 0 {
		t.Fatalf("offered: %+v", d)
	}
	d = Decide(info, Capabilities{}, Request{AudioIndex: -1, SubtitleIndex: 1008, ExternalSubtitles: []int{1007}}, nil)
	if d.Subtitle != "" || len(d.Warnings) != 1 || d.Warnings[0].Code != WarnSubtitleTrackMissing {
		t.Fatalf("not offered: %+v", d)
	}
}
