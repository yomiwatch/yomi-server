package play

import (
	"testing"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

var noTracks = Request{AudioIndex: -1, SubtitleIndex: -1}

func limited(kbps int) Request { r := noTracks; r.MaxKbps = kbps; return r }

func checkStep(t *testing.T, d Decision, kbps, boxW, boxH, outH int) {
	t.Helper()
	if d.Method != "video" || d.VideoCopy {
		t.Fatalf("Method = %q VideoCopy = %v, want a video transcode", d.Method, d.VideoCopy)
	}
	if d.VideoKbps != kbps || d.BoxWidth != boxW || d.BoxHeight != boxH || d.OutHeight != outH {
		t.Fatalf("step = %d kbps box %dx%d out %d, want %d kbps box %dx%d out %d",
			d.VideoKbps, d.BoxWidth, d.BoxHeight, d.OutHeight, kbps, boxW, boxH, outH)
	}
}

func TestDecideRemuxWhenItFits(t *testing.T) {
	info := probe.Info{BitRate: 6_000_000,
		Video: probe.Video{Codec: "h264", Width: 1920, Height: 1080, BitDepth: 8},
		Audio: []probe.Audio{{Index: 1, Codec: "aac", Channels: 2}}}
	d := Decide(info, DefaultCapabilities(), limited(7000), nil)
	if d.Method != "remux" || !d.VideoCopy || d.VideoKbps != 0 || d.BoxWidth != 0 || d.OutHeight != 0 {
		t.Fatalf("got %+v, want remux without a step", d)
	}
}

func TestDecideStepsDown(t *testing.T) {
	info := probe.Info{BitRate: 40_000_000,
		Video: probe.Video{Codec: "hevc", Profile: "Main 10", Width: 3840, Height: 2160, BitDepth: 10, HDR: "hdr10"},
		// FLAC stereo is transcoded to AAC stereo under a limit: 192 kbit/s.
		Audio: []probe.Audio{{Index: 1, Codec: "flac", Channels: 2}}}
	for _, tc := range []struct{ max, kbps, w, h int }{
		{9000, 8000, 1920, 1080},
		{5000, 4000, 1280, 720},
		{2500, 1800, 854, 480},
	} {
		d := Decide(info, DefaultCapabilities(), limited(tc.max), nil)
		checkStep(t, d, tc.kbps, tc.w, tc.h, tc.h)
		if d.AudioCodec != "aac" || d.AudioChannels != 2 {
			t.Fatalf("max %d: audio %q %d, want aac 2", tc.max, d.AudioCodec, d.AudioChannels)
		}
		if d.VideoKbps+AudioKbps(d) > tc.max {
			t.Fatalf("max %d: %d + %d over the limit", tc.max, d.VideoKbps, AudioKbps(d))
		}
	}
}

func TestDecideLimitedAudio(t *testing.T) {
	video := probe.Video{Codec: "h264", Width: 1920, Height: 1080, BitDepth: 8}
	dts := probe.Audio{Index: 1, Codec: "dts", Profile: "DTS", Channels: 6}

	// Transcoded video (unknown bitrate): DTS is transcoded too.
	d := Decide(probe.Info{Video: video, Audio: []probe.Audio{dts}}, DefaultCapabilities(), limited(10000), nil)
	if d.Method != "video" || d.AudioCodec != "eac3" || d.AudioChannels != 6 {
		t.Fatalf("eac3 caps: got %q %q %d, want video eac3 6", d.Method, d.AudioCodec, d.AudioChannels)
	}
	caps := DefaultCapabilities()
	caps.Audio = []string{"aac", "ac3", "dts"}
	d = Decide(probe.Info{Video: video, Audio: []probe.Audio{dts}}, caps, limited(10000), nil)
	if d.AudioCodec != "aac" || d.AudioChannels != 2 {
		t.Fatalf("no eac3 caps: got %q %d, want aac 2", d.AudioCodec, d.AudioChannels)
	}

	// AC-3 is kept as it is.
	d = Decide(probe.Info{Video: video, Audio: []probe.Audio{{Index: 1, Codec: "ac3", Channels: 6}}}, DefaultCapabilities(), limited(10000), nil)
	if d.Method != "video" || d.AudioCodec != "copy" || d.AudioChannels != 6 {
		t.Fatalf("ac3: got %q %q %d, want video copy 6", d.Method, d.AudioCodec, d.AudioChannels)
	}

	// Video that fits: DTS stays copied, the audio rule only applies to a video transcode.
	d = Decide(probe.Info{BitRate: 6_000_000, Video: video, Audio: []probe.Audio{dts}}, DefaultCapabilities(), limited(7000), nil)
	if d.Method != "remux" || d.AudioCodec != "copy" {
		t.Fatalf("fits: got %q %q, want remux copy", d.Method, d.AudioCodec)
	}
}

func TestDecideLimitEdges(t *testing.T) {
	aac := []probe.Audio{{Index: 1, Codec: "aac", Channels: 2}}
	caps := DefaultCapabilities()

	// Unknown bitrate: does not fit, so transcoded.
	d := Decide(probe.Info{Video: probe.Video{Codec: "h264", Width: 1920, Height: 1080}, Audio: aac}, caps, limited(20000), nil)
	checkStep(t, d, 8000, 1920, 1080, 1080)

	// A 720p source starts at 720p: never upscaled.
	d = Decide(probe.Info{Video: probe.Video{Codec: "h264", Width: 1280, Height: 720}, Audio: aac}, caps, limited(20000), nil)
	checkStep(t, d, 4000, 1280, 720, 720)

	// A wide film counts as 1080p and keeps its height.
	d = Decide(probe.Info{Video: probe.Video{Codec: "h264", Width: 1920, Height: 800}, Audio: aac}, caps, limited(20000), nil)
	checkStep(t, d, 8000, 1920, 1080, 800)

	// A source smaller than every box: 360p step, its own height.
	d = Decide(probe.Info{Video: probe.Video{Codec: "h264", Width: 320, Height: 240}, Audio: aac}, caps, limited(20000), nil)
	checkStep(t, d, 900, 640, 360, 240)

	// A limit below the lowest step: still 360p, never refused.
	d = Decide(probe.Info{Video: probe.Video{Codec: "h264", Width: 1920, Height: 1080}, Audio: aac}, caps, limited(300), nil)
	checkStep(t, d, 900, 640, 360, 360)

	// Image subtitle burn-in under a limit keeps the burn-in and gets a step.
	req := limited(5000)
	req.SubtitleIndex = 2
	d = Decide(probe.Info{BitRate: 1_000_000, Video: probe.Video{Codec: "h264", Width: 1920, Height: 1080}, Audio: aac,
		Subtitles: []probe.Subtitle{{Index: 2, Codec: "hdmv_pgs_subtitle", Image: true}}}, caps, req, nil)
	checkStep(t, d, 4000, 1280, 720, 720)
	if d.Subtitle != "burnIn" || d.SubtitleIndex != 2 {
		t.Fatalf("subtitle = %q %d, want burnIn 2", d.Subtitle, d.SubtitleIndex)
	}

	// Dolby Vision without HDR10: copied at home, transcoded under a limit,
	// on any encoder; the transcode keeps the colour warning (its colours
	// may be off too).
	dv := probe.Info{Video: probe.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Width: 3840, Height: 2160, HDR: "dv"}, Audio: aac}
	for _, hwv := range []bool{false, true} {
		req := limited(5000)
		req.HWVideo, req.HWHEVC = hwv, hwv
		d = Decide(dv, caps, req, nil)
		checkStep(t, d, 4000, 1280, 720, 720)
		if len(d.Warnings) != 1 || d.Warnings[0].Code != WarnDolbyVisionNoHDR10 {
			t.Fatalf("hw %v: warnings = %v, want %s", hwv, d.Warnings, WarnDolbyVisionNoHDR10)
		}
	}
	// A Dolby Vision source with an HDR10 base layer gets no warning.
	dvHDR10 := dv
	dvHDR10.Video.HDR = "dv-hdr10"
	if d = Decide(dvHDR10, caps, limited(5000), nil); len(d.Warnings) != 0 {
		t.Fatalf("dv-hdr10: warnings = %v, want none", d.Warnings)
	}
}

func TestEstimatedKbps(t *testing.T) {
	remux := Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", SourceAudioCodec: "aac"}
	if k := EstimatedKbps(remux, probe.Info{BitRate: 6_000_000}); k != 6000 {
		t.Errorf("remux = %d, want 6000", k)
	}
	// An unknown container bitrate counts as the ladder top, not 0 (M6).
	if k := EstimatedKbps(remux, probe.Info{}); k != Ladder[0].VideoKbps {
		t.Errorf("remux without bitrate = %d, want %d", k, Ladder[0].VideoKbps)
	}
	lim := Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, AudioIndex: 1, AudioCodec: "eac3", AudioChannels: 6, SourceWidth: 3840}
	if k := EstimatedKbps(lim, probe.Info{BitRate: 40_000_000}); k != 4640 {
		t.Errorf("limited = %d, want 4640", k)
	}
	unl := Decision{Method: "video", VideoCodec: "h264", AudioIndex: 1, AudioCodec: "aac", AudioChannels: 2, SourceWidth: 1920}
	if k := EstimatedKbps(unl, probe.Info{}); k != 8192 {
		t.Errorf("unlimited = %d, want 8192", k)
	}
	if MinLimitedKbps != Ladder[len(Ladder)-1].VideoKbps+192 {
		t.Errorf("MinLimitedKbps = %d", MinLimitedKbps)
	}
}

func TestAudioKbps(t *testing.T) {
	for _, tc := range []struct {
		d    Decision
		want int
	}{
		{Decision{AudioIndex: -1}, 0},
		{Decision{AudioIndex: 1, AudioCodec: "aac"}, 192},
		{Decision{AudioIndex: 1, AudioCodec: "eac3"}, 640},
		{Decision{AudioIndex: 1, AudioCodec: "copy", SourceAudioCodec: "aac"}, 256},
		{Decision{AudioIndex: 1, AudioCodec: "copy", SourceAudioCodec: "ac3"}, 640},
		{Decision{AudioIndex: 1, AudioCodec: "copy", SourceAudioCodec: "eac3"}, 768},
		{Decision{AudioIndex: 1, AudioCodec: "copy", SourceAudioCodec: "opus"}, 256},
		{Decision{AudioIndex: 1, AudioCodec: "copy", SourceAudioCodec: "mp3"}, 320},
	} {
		if got := AudioKbps(tc.d); got != tc.want {
			t.Errorf("AudioKbps(%+v) = %d, want %d", tc.d, got, tc.want)
		}
	}
}

// M5: when the budget left after surround audio is below the lowest step,
// the audio becomes AAC stereo so the 360p floor fits; with room, surround
// stays.
func TestDecideSlowLinkStereoAudio(t *testing.T) {
	video := probe.Video{Codec: "h264", Width: 1920, Height: 1080, BitDepth: 8}
	for _, tc := range []struct {
		name      string
		audio     probe.Audio
		max       int
		codec     string
		channels  int
		audioKbps int
	}{
		{"copied eac3, slow", probe.Audio{Index: 1, Codec: "eac3", Channels: 6}, 1500, "aac", 2, 192},
		{"copied ac3, slow", probe.Audio{Index: 1, Codec: "ac3", Channels: 6}, 1500, "aac", 2, 192},
		{"dts made eac3, slow", probe.Audio{Index: 1, Codec: "dts", Profile: "DTS-HD MA", Channels: 6}, 1500, "aac", 2, 192},
		{"copied eac3, room", probe.Audio{Index: 1, Codec: "eac3", Channels: 6}, 1700, "copy", 6, 768},
		{"dts made eac3, room", probe.Audio{Index: 1, Codec: "dts", Profile: "DTS-HD MA", Channels: 6}, 1600, "eac3", 6, 640},
		{"copied aac stereo, slow", probe.Audio{Index: 1, Codec: "aac", Channels: 2}, 1092, "copy", 2, 256},
	} {
		info := probe.Info{BitRate: 40_000_000, Video: video, Audio: []probe.Audio{tc.audio}}
		d := Decide(info, DefaultCapabilities(), limited(tc.max), nil)
		if d.AudioCodec != tc.codec || d.AudioChannels != tc.channels || AudioKbps(d) != tc.audioKbps {
			t.Errorf("%s: audio %s %d ch (%d kbps), want %s %d ch (%d kbps)", tc.name,
				d.AudioCodec, d.AudioChannels, AudioKbps(d), tc.codec, tc.channels, tc.audioKbps)
		}
		checkStep(t, d, 900, 640, 360, 360)
	}
	// Without a limit, surround stays whatever the source.
	info := probe.Info{BitRate: 40_000_000, Video: video, Audio: []probe.Audio{{Index: 1, Codec: "eac3", Channels: 6}}}
	if d := Decide(info, DefaultCapabilities(), noTracks, nil); d.AudioCodec != "copy" {
		t.Errorf("unlimited: audio %s, want copy", d.AudioCodec)
	}
}
