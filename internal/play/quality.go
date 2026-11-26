package play

import "github.com/yomiwatch/yomi-server/internal/probe"

// Rung is one step of the quality ladder for viewers outside the home.
type Rung struct{ Width, Height, VideoKbps int }

// Ladder holds the steps from high to low (C1). The top step equals the
// unlimited 1080p transcode bitrate; there is no 4K transcode step.
var Ladder = []Rung{{1920, 1080, 8000}, {1280, 720, 4000}, {854, 480, 1800}, {640, 360, 900}}

// MinLimitedKbps is the lowest step plus transcoded AAC: 900 + 192.
const MinLimitedKbps = 1092

// fits reports whether a source can be copied within a limit (C2). An
// unknown bitrate does not fit.
func fits(info probe.Info, limitKbps int) bool {
	return info.BitRate > 0 && info.BitRate/1000 <= limitKbps
}

// limitedAudioCopyable reports whether a copied audio codec is kept when the
// video is transcoded under a limit (C4).
func limitedAudioCopyable(codec string) bool {
	switch codec {
	case "aac", "ac3", "eac3", "opus", "mp3":
		return true
	}
	return false
}

// chooseRung picks the first step the source reaches (in at least one
// dimension) whose video bitrate is within videoBudget; when none is, the
// last applicable step (C3). 360p always applies, so it never upscales and
// never refuses.
func chooseRung(srcW, srcH, videoBudget int) Rung {
	last := Ladder[len(Ladder)-1]
	for i, r := range Ladder {
		if i < len(Ladder)-1 && srcW < r.Width && srcH < r.Height {
			continue
		}
		if r.VideoKbps <= videoBudget {
			return r
		}
	}
	return last
}

// fitHeight is the height of a srcW×srcH video scaled into the box keeping
// its aspect ratio, never upscaled, rounded down to even. An unknown size
// gives the box height.
func fitHeight(srcW, srcH int, r Rung) int {
	if srcW <= 0 || srcH <= 0 {
		return r.Height
	}
	h := srcH
	if srcW > r.Width || srcH > r.Height {
		if srcW*r.Height > srcH*r.Width { // wider than the box: width decides
			h = srcH * r.Width / srcW
		} else {
			h = r.Height
		}
	}
	return h &^ 1
}

// AudioKbps estimates a decision's audio bitrate (C4 table).
func AudioKbps(d Decision) int {
	if d.AudioIndex < 0 {
		return 0
	}
	switch d.AudioCodec {
	case "eac3":
		return 640
	case "aac":
		return 192
	}
	switch d.SourceAudioCodec {
	case "aac", "opus":
		return 256
	case "ac3":
		return 640
	case "eac3":
		return 768
	case "mp3":
		return 320
	}
	// Other copied codecs (DTS, FLAC, PCM) only occur without a step; a
	// generous estimate.
	return 1536
}

// EstimatedKbps is what a session uses: the container bitrate for copied
// video (info.BitRate/1000; unknown = the ladder top, so it still counts
// against the upload), else VideoKbps + AudioKbps (VideoKbps 0 =
// unlimited: 8000/20000 as BuildArgs).
func EstimatedKbps(d Decision, info probe.Info) int {
	if d.VideoCopy {
		if info.BitRate <= 0 {
			return Ladder[0].VideoKbps
		}
		return info.BitRate / 1000
	}
	v := d.VideoKbps
	if v == 0 {
		v = 8000
		if d.SourceWidth > 1920 {
			v = 20000
		}
	}
	return v + AudioKbps(d)
}
