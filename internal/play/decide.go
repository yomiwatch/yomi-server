// Package play bevat de afspeelbeslissing: ompakken, alleen audio omzetten of video omzetten.
package play

import (
	"fmt"
	"slices"

	"github.com/flowan/yomi-server/internal/probe"
)

// Capabilities beschrijft wat de tv kan afspelen.
type Capabilities struct {
	Video                   []string // "h264","hevc","hevc-main10","vp9","av1"
	Audio                   []string
	HDR10, HLG, DolbyVision bool
	MaxWidth                int // 0 = geen limiet
}

// DefaultCapabilities geeft de waarden uit de tv-proef.
func DefaultCapabilities() Capabilities {
	return Capabilities{
		Video:    []string{"h264", "hevc", "hevc-main10", "vp9"},
		Audio:    []string{"aac", "ac3", "eac3", "flac", "opus", "dts"},
		HDR10:    true,
		MaxWidth: 3840,
	}
}

// Request is het verzoek van de app. -1 = automatisch / geen.
type Request struct {
	AudioIndex, SubtitleIndex int
	HWVideo                   bool // hardware-encoder voor H.264 beschikbaar
	HWHEVC                    bool // die hardware kan ook HEVC maken
}

// Decision is de uitkomst van Decide.
type Decision struct {
	Method        string // "ompakken", "audio", "video"
	VideoCopy     bool
	VideoCodec    string // "copy", "h264", "hevc"
	AudioIndex    int    // -1 = geen audio
	AudioCodec    string // "copy", "eac3", "aac"
	AudioChannels int
	Subtitle      string // "", "vtt", "inbranden"
	SubtitleIndex int
	Warnings      []string

	// Eigenschappen van de bron, voor BuildArgs (tonemapping, schalen, hvc1-tag).
	SourceVideoCodec string // probe.Video.Codec
	SourceHDR        string // "", "hdr10", "hlg", "dv", "dv-hdr10"
	SourceWidth      int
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

// VideoSignature is de faalsignatuur van de video van een bestand.
func VideoSignature(v probe.Video) string {
	s := videoKey(v)
	if v.HDR != "" {
		s += "-" + v.HDR
	}
	return s
}

// AudioSignature is de faalsignatuur van een audiospoor.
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

// videoCopyOK geeft of video gekopieerd kan worden, en of dat met een waarschuwing gaat.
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

// IsTextSubtitle meldt of een ondertitelcodec tekst is (naar WebVTT om te
// zetten); andere ondertitels kunnen alleen ingebrand worden.
func IsTextSubtitle(codec string) bool {
	switch codec {
	case "subrip", "srt", "ass", "ssa", "mov_text", "webvtt":
		return true
	}
	return false
}

// Decide bepaalt hoe een bestand wordt afgespeeld.
func Decide(info probe.Info, caps Capabilities, req Request, failures []string) Decision {
	d := Decision{AudioIndex: -1, SubtitleIndex: -1,
		SourceVideoCodec: info.Video.Codec, SourceHDR: info.Video.HDR, SourceWidth: info.Video.Width}

	// Ondertitel.
	forceVideo := false
	if req.SubtitleIndex >= 0 {
		i := slices.IndexFunc(info.Subtitles, func(s probe.Subtitle) bool { return s.Index == req.SubtitleIndex })
		switch {
		case i < 0:
			d.Warnings = append(d.Warnings, fmt.Sprintf("ondertitelspoor %d bestaat niet, geen ondertiteling", req.SubtitleIndex))
		case info.Subtitles[i].Image || !IsTextSubtitle(info.Subtitles[i].Codec):
			d.Subtitle, d.SubtitleIndex = "inbranden", req.SubtitleIndex
			forceVideo = true
		default:
			d.Subtitle, d.SubtitleIndex = "vtt", req.SubtitleIndex
		}
	}

	// Audio.
	audioTranscode := false
	if len(info.Audio) > 0 {
		a := info.Audio[0]
		if i := slices.IndexFunc(info.Audio, func(x probe.Audio) bool { return req.AudioIndex >= 0 && x.Index == req.AudioIndex }); i >= 0 {
			a = info.Audio[i]
		} else if i := slices.IndexFunc(info.Audio, func(x probe.Audio) bool { return x.Default }); i >= 0 {
			a = info.Audio[i]
		}
		d.AudioIndex = a.Index
		failed := slices.Contains(failures, AudioSignature(a))
		if audioCopyable(a, caps) && !failed {
			d.AudioCodec, d.AudioChannels = "copy", a.Channels
		} else {
			audioTranscode = true
			if a.Channels >= 6 && slices.Contains(caps.Audio, "eac3") && a.Codec != "eac3" && !slices.Contains(failures, "audio-eac3") {
				d.AudioCodec, d.AudioChannels = "eac3", min(a.Channels, 6)
			} else {
				d.AudioCodec, d.AudioChannels = "aac", 2
			}
		}
	}

	// Video.
	ok, warn := videoCopyOK(info.Video, caps, req.HWVideo)
	if forceVideo || slices.Contains(failures, VideoSignature(info.Video)) {
		ok, warn = false, false
	}
	if ok {
		d.VideoCopy, d.VideoCodec = true, "copy"
		if warn {
			d.Warnings = append(d.Warnings, "Dolby Vision zonder HDR10-basis: kleuren kunnen afwijken")
		}
	} else {
		d.VideoCodec = "h264"
		if slices.Contains(caps.Video, "hevc") && req.HWVideo && req.HWHEVC && !slices.Contains(failures, "video-hevc") {
			d.VideoCodec = "hevc"
		}
	}

	switch {
	case !d.VideoCopy:
		d.Method = "video"
	case audioTranscode:
		d.Method = "audio"
	default:
		d.Method = "ompakken"
	}
	return d
}
