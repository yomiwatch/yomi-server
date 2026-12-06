// Package play holds the playback decision (remux, transcode audio only or
// transcode video) and the HLS sessions that carry it out.
package play

import (
	"fmt"
	"slices"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

// Capabilities describes what the TV can play.
type Capabilities struct {
	Video                   []string // "h264","hevc","hevc-main10","vp9","av1"
	Audio                   []string
	HDR10, HLG, DolbyVision bool
	MaxWidth                int // 0 = no limit
}

// DefaultCapabilities returns the values from the TV trial.
func DefaultCapabilities() Capabilities {
	return Capabilities{
		Video:    []string{"h264", "hevc", "hevc-main10", "vp9"},
		Audio:    []string{"aac", "ac3", "eac3", "flac", "opus", "dts"},
		HDR10:    true,
		MaxWidth: 3840,
	}
}

// Request is the app's request. -1 = automatic / none.
type Request struct {
	AudioIndex, SubtitleIndex int
	HWVideo                   bool // hardware encoder for H.264 available
	HWHEVC                    bool // that hardware can also encode HEVC
	MaxKbps                   int  // 0 = no limit (home); else video + audio budget in kbit/s
	// ExternalSubtitles are the indices of the external text tracks (sidecar
	// or downloaded files) on offer; they are not tracks of the file.
	ExternalSubtitles []int
}

// Warning codes in Decision.Warnings. They are stable: the TV app
// translates them.
const (
	// WarnSubtitleTrackMissing: the requested subtitle track does not exist;
	// playback continues without subtitles.
	WarnSubtitleTrackMissing = "subtitle_track_missing"
	// WarnDolbyVisionNoHDR10: Dolby Vision without an HDR10 base layer is
	// passed through to a TV without Dolby Vision; colours may be off.
	WarnDolbyVisionNoHDR10 = "dolby_vision_without_hdr10"
)

// Warning is a non-fatal remark about a Decision: a stable Code for the
// app to translate and an English Message for logs and developers.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Decision is the result of Decide.
type Decision struct {
	Method        string // "remux", "audio", "video"
	VideoCopy     bool
	VideoCodec    string // "copy", "h264", "hevc"
	AudioIndex    int    // -1 = no audio
	AudioCodec    string // "copy", "eac3", "aac"
	AudioChannels int
	Subtitle      string // "", "vtt", "burnIn"
	SubtitleIndex int
	Warnings      []Warning

	// Properties of the source, for BuildArgs (tone mapping, scaling, hvc1 tag).
	SourceVideoCodec string // probe.Video.Codec
	SourceHDR        string // "", "hdr10", "hlg", "dv", "dv-hdr10"
	SourceWidth      int
	SourceHeight     int
	SourceAudioCodec string // probe.Audio.Codec of the chosen track ("" = no audio)

	// Quality step under a bitrate limit (see Ladder). All 0 without a limit.
	VideoKbps           int // video bitrate in kbit/s; 0 = today's defaults
	BoxWidth, BoxHeight int // box the video is scaled into; 0 = no box
	OutHeight           int // height after scaling into the box; set only when VideoKbps > 0
}

func videoKey(v probe.Video) string {
	if v.Codec == "hevc" {
		if v.BitDepth >= 10 || v.Profile == "Main 10" {
			return "hevc-main10"
		}
		return "hevc"
	}
	return v.Codec
}

// VideoSignature is the failure signature of a file's video.
func VideoSignature(v probe.Video) string {
	s := videoKey(v)
	if v.HDR != "" {
		s += "-" + v.HDR
	}
	return s
}

// AudioSignature is the failure signature of an audio track.
func AudioSignature(a probe.Audio) string { return "audio-" + a.Codec }

func audioCopyable(a probe.Audio, caps Capabilities) bool {
	if !slices.Contains(caps.Audio, a.Codec) {
		return false
	}
	if a.Codec == "dts" {
		switch a.Profile {
		case "", "DTS", "DTS-ES", "DTS 96/24":
		default:
			return false
		}
	}
	return true
}

// videoCopyOK reports whether the video can be copied, and whether that comes with a warning.
func videoCopyOK(v probe.Video, caps Capabilities, hw bool) (ok, warn bool) {
	if !slices.Contains(caps.Video, videoKey(v)) {
		return false, false
	}
	if caps.MaxWidth > 0 && v.Width > caps.MaxWidth {
		return false, false
	}
	switch v.HDR {
	case "":
		return true, false
	case "hdr10":
		return caps.HDR10, false
	case "hlg":
		return caps.HLG, false
	case "dv-hdr10":
		return caps.DolbyVision || caps.HDR10, false
	case "dv":
		if caps.DolbyVision {
			return true, false
		}
		if hw {
			return false, false
		}
		return true, true
	}
	return true, false
}

// IsTextSubtitle reports whether a subtitle codec is text (convertible to
// WebVTT); other subtitles can only be burned in.
func IsTextSubtitle(codec string) bool {
	switch codec {
	case "subrip", "srt", "ass", "ssa", "mov_text", "webvtt":
		return true
	}
	return false
}

// Decide determines how a file is played.
func Decide(info probe.Info, caps Capabilities, req Request, failures []string) Decision {
	d := Decision{AudioIndex: -1, SubtitleIndex: -1,
		SourceVideoCodec: info.Video.Codec, SourceHDR: info.Video.HDR, SourceWidth: info.Video.Width,
		SourceHeight: info.Video.Height}
	limited := req.MaxKbps > 0

	// Subtitle.
	forceVideo := false
	if req.SubtitleIndex >= 0 {
		i := slices.IndexFunc(info.Subtitles, func(s probe.Subtitle) bool { return s.Index == req.SubtitleIndex })
		switch {
		case i < 0 && slices.Contains(req.ExternalSubtitles, req.SubtitleIndex):
			d.Subtitle, d.SubtitleIndex = "vtt", req.SubtitleIndex
		case i < 0:
			d.Warnings = append(d.Warnings, Warning{Code: WarnSubtitleTrackMissing,
				Message: fmt.Sprintf("subtitle track %d does not exist, playing without subtitles", req.SubtitleIndex)})
		case info.Subtitles[i].Image || !IsTextSubtitle(info.Subtitles[i].Codec):
			d.Subtitle, d.SubtitleIndex = "burnIn", req.SubtitleIndex
			forceVideo = true
		default:
			d.Subtitle, d.SubtitleIndex = "vtt", req.SubtitleIndex
		}
	}

	// Audio.
	audioTranscode := false
	var track probe.Audio
	transcodeAudio := func(a probe.Audio) {
		audioTranscode = true
		if a.Channels >= 6 && slices.Contains(caps.Audio, "eac3") && a.Codec != "eac3" && !slices.Contains(failures, "audio-eac3") {
			d.AudioCodec, d.AudioChannels = "eac3", min(a.Channels, 6)
		} else {
			d.AudioCodec, d.AudioChannels = "aac", 2
		}
	}
	if len(info.Audio) > 0 {
		a := info.Audio[0]
		if i := slices.IndexFunc(info.Audio, func(x probe.Audio) bool { return req.AudioIndex >= 0 && x.Index == req.AudioIndex }); i >= 0 {
			a = info.Audio[i]
		} else if i := slices.IndexFunc(info.Audio, func(x probe.Audio) bool { return x.Default }); i >= 0 {
			a = info.Audio[i]
		}
		track = a
		d.AudioIndex, d.SourceAudioCodec = a.Index, a.Codec
		failed := slices.Contains(failures, AudioSignature(a))
		if audioCopyable(a, caps) && !failed {
			d.AudioCodec, d.AudioChannels = "copy", a.Channels
		} else {
			transcodeAudio(a)
		}
	}

	// Video.
	ok, warn := videoCopyOK(info.Video, caps, req.HWVideo)
	if forceVideo || slices.Contains(failures, VideoSignature(info.Video)) {
		ok, warn = false, false
	}
	// Under a limit, a source that does not fit (C2) is transcoded.
	if limited && ok && !fits(info, req.MaxKbps) {
		ok, warn = false, false
	}
	dvWarning := Warning{Code: WarnDolbyVisionNoHDR10, Message: "Dolby Vision without an HDR10 base layer: colours may be off"}
	if ok {
		d.VideoCopy, d.VideoCodec = true, "copy"
		if warn {
			d.Warnings = append(d.Warnings, dvWarning)
		}
	} else {
		d.VideoCodec = "h264"
		if slices.Contains(caps.Video, "hevc") && req.HWVideo && req.HWHEVC && !slices.Contains(failures, "video-hevc") {
			d.VideoCodec = "hevc"
		}
	}

	if limited && !d.VideoCopy {
		// C4: with the video transcoded, keep only compact audio codecs.
		if d.AudioCodec == "copy" && !limitedAudioCopyable(track.Codec) {
			transcodeAudio(track)
		}
		// A link too slow for even the lowest step next to surround audio:
		// AAC stereo instead, so the 360p floor fits (M5).
		surround := d.AudioCodec == "eac3" || d.AudioCodec == "copy" && (track.Codec == "ac3" || track.Codec == "eac3")
		if surround && req.MaxKbps-AudioKbps(d) < Ladder[len(Ladder)-1].VideoKbps {
			audioTranscode = true
			d.AudioCodec, d.AudioChannels = "aac", 2
		}
		r := chooseRung(d.SourceWidth, d.SourceHeight, req.MaxKbps-AudioKbps(d))
		d.VideoKbps, d.BoxWidth, d.BoxHeight = r.VideoKbps, r.Width, r.Height
		d.OutHeight = fitHeight(d.SourceWidth, d.SourceHeight, r)
		// Dolby Vision without HDR10 transcoded to a step, on any encoder:
		// the colours may be off as well. (Without a limit unchanged.)
		if d.SourceHDR == "dv" {
			d.Warnings = append(d.Warnings, dvWarning)
		}
	}

	switch {
	case !d.VideoCopy:
		d.Method = "video"
	case audioTranscode:
		d.Method = "audio"
	default:
		d.Method = "remux"
	}
	return d
}
