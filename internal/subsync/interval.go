package subsync

import "time"

// Interval is a stretch of speech in a video's audio, from Start to End
// (internal/speech finds them; AlignAudio aligns a subtitle against them).
type Interval struct {
	Start, End time.Duration
}
