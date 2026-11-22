package play

import (
	"slices"
	"testing"

	"github.com/flowan/yomi-server/internal/probe"
)

func TestDecide(t *testing.T) {
	h264 := probe.Video{Codec: "h264", Profile: "High", Width: 1920, Height: 1080, BitDepth: 8}
	hevc10 := probe.Video{Codec: "hevc", Profile: "Main 10", Width: 3840, Height: 2160, BitDepth: 10, HDR: "hdr10"}
	aac := probe.Audio{Index: 1, Codec: "aac", Channels: 2, Default: true}

	tests := []struct {
		name     string
		info     probe.Info
		req      Request
		failures []string
		hw       bool
		want     Decision
		warn     bool
	}{
		{"h264 aac ompakken", probe.Info{Video: h264, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"hevc eac3 ompakken", probe.Info{Video: hevc10, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"hevc main10 hdr10 truehd -> audio eac3", probe.Info{Video: hevc10, Audio: []probe.Audio{{Index: 1, Codec: "truehd", Channels: 8}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"dts-hd ma -> audio", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "dts", Profile: "DTS-HD MA", Channels: 8}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"dts core copy", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "dts", Profile: "DTS", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"av1 -> video h264", probe.Info{Video: probe.Video{Codec: "av1", Width: 1920, BitDepth: 8}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"av1 with hw -> hevc", probe.Info{Video: probe.Video{Codec: "av1", Width: 1920, BitDepth: 8}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, nil, true,
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"pgs inbranden", probe.Info{Video: h264, Audio: []probe.Audio{aac}, Subtitles: []probe.Subtitle{{Index: 2, Codec: "hdmv_pgs_subtitle", Image: true}}},
			Request{AudioIndex: -1, SubtitleIndex: 2}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "inbranden", SubtitleIndex: 2}, false},
		{"srt vtt", probe.Info{Video: h264, Audio: []probe.Audio{aac}, Subtitles: []probe.Subtitle{{Index: 2, Codec: "subrip"}}},
			Request{AudioIndex: -1, SubtitleIndex: 2}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, Subtitle: "vtt", SubtitleIndex: 2}, false},
		{"onbekende ondertitel", probe.Info{Video: h264, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: 9}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, true},
		{"dv zonder basis, geen hw -> copy + waarschuwing", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "dv"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, true},
		{"dv zonder basis, hw -> video", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "dv"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, nil, true,
			Decision{Method: "video", VideoCodec: "hevc", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"dv-hdr10 copy", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "dv-hdr10"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"geen geschikt audiospoor -> eerste omzetten", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "truehd", Channels: 8, Default: false}, {Index: 2, Codec: "aac", Channels: 2}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"gevraagd audiospoor", probe.Info{Video: h264, Audio: []probe.Audio{aac, {Index: 3, Codec: "ac3", Channels: 6}}},
			Request{AudioIndex: 3, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 3, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"stereo truehd -> aac", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "truehd", Channels: 2}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"geen audio", probe.Info{Video: h264},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: -1, SubtitleIndex: -1}, false},
		{"failure hevc-main10-hdr10 -> video", probe.Info{Video: hevc10, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, []string{"hevc-main10-hdr10"}, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 6, SubtitleIndex: -1}, false},
		{"failure video-hevc -> h264 ondanks hw", probe.Info{Video: probe.Video{Codec: "av1", Width: 1920}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, []string{"video-hevc"}, true,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"failure audio-eac3 -> aac stereo", probe.Info{Video: h264, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, []string{"audio-eac3"}, false,
			Decision{Method: "audio", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"te breed -> video", probe.Info{Video: probe.Video{Codec: "h264", Width: 7680}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
		{"hlg niet ondersteund -> video", probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "hlg"}, Audio: []probe.Audio{aac}},
			Request{AudioIndex: -1, SubtitleIndex: -1}, nil, false,
			Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.HWVideo, tc.req.HWHEVC = tc.hw, tc.hw
			got := Decide(tc.info, DefaultCapabilities(), tc.req, tc.failures)
			if (len(got.Warnings) > 0) != tc.warn {
				t.Errorf("warnings = %v, wil waarschuwing: %v", got.Warnings, tc.warn)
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
		t.Error("dts ontbreekt")
	}
}

func TestDecideSourceFields(t *testing.T) {
	info := probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, HDR: "hdr10"}}
	d := Decide(info, DefaultCapabilities(), Request{AudioIndex: -1, SubtitleIndex: -1}, nil)
	if d.SourceHDR != "hdr10" || d.SourceWidth != 3840 || d.SourceVideoCodec != "hevc" {
		t.Fatalf("got %+v", d)
	}
}

// Hardware met alleen een H.264-encoder mag nooit HEVC als doel krijgen.
func TestDecideHEVCNeedsHWHEVC(t *testing.T) {
	info := probe.Info{Video: probe.Video{Codec: "av1", Width: 1920, BitDepth: 8}, Audio: []probe.Audio{{Index: 1, Codec: "aac", Channels: 2}}}
	caps := DefaultCapabilities()
	if d := Decide(info, caps, Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true}, nil); d.VideoCodec != "h264" {
		t.Fatalf("zonder HWHEVC: VideoCodec = %q, wil h264", d.VideoCodec)
	}
	if d := Decide(info, caps, Request{AudioIndex: -1, SubtitleIndex: -1, HWVideo: true, HWHEVC: true}, nil); d.VideoCodec != "hevc" {
		t.Fatalf("met HWHEVC: VideoCodec = %q, wil hevc", d.VideoCodec)
	}
	// HWHEVC zonder HWVideo telt niet.
	if d := Decide(info, caps, Request{AudioIndex: -1, SubtitleIndex: -1, HWHEVC: true}, nil); d.VideoCodec != "h264" {
		t.Fatalf("alleen HWHEVC: VideoCodec = %q, wil h264", d.VideoCodec)
	}
}
