// Package speech finds where speech is in a video's audio.
package speech

import (
	"bufio"
	"errors"
	"io"
	"math"
	"sort"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

const (
	sampleRate   = 16000
	frameSamples = 480 // 30 ms
	frameLen     = time.Second * frameSamples / sampleRate

	// Thresholds. The values come from the plan (audio-subtitle-sync) and
	// have only been validated on synthetic noise; tune them on real videos
	// (the audio-sync tuning task), like subsync.DefaultOptions.
	//
	// hangover bridges dips of up to 200 ms inside speech (syllable gaps); it
	// does not extend the end of speech, because speech ends must stay within
	// 100 ms of the real end (the aligner pads speech itself).
	floorWindow = 1000 // frames in 30 s
	floorQ      = 0.10 // noise floor = this percentile of the window
	marginDB    = 9.0  // speech is this far above the noise floor
	// minFloorDB keeps digital silence plus faint dither from counting as
	// speech: about -70 dBFS (10 LSB, 10*log10(10^2+1) dB in energy units).
	minFloorDB = 20.0

	hangover  = 200 * time.Millisecond // gaps up to this stay inside speech
	minSpeech = 150 * time.Millisecond // shorter speech is dropped
	mergeGap  = 300 * time.Millisecond // intervals closer than this merge
)

// Detect reads 16 kHz mono signed 16-bit little-endian PCM and returns the
// speech intervals, sorted and disjoint. It streams the input in 30 ms frames
// and keeps only the last 30 s of frame energies in memory.
//
// A frame is speech when its energy in the 300-3400 Hz band is 9 dB above the
// noise floor (10th percentile of the last 30 s). Gaps up to 200 ms inside
// speech are bridged, speech under 150 ms is dropped, and intervals less than
// 300 ms apart are merged.
func Detect(pcm io.Reader) ([]subsync.Interval, error) {
	r := bufio.NewReaderSize(pcm, 64*1024)
	hp := highpass(300)
	lp := lowpass(3400)
	var (
		raw    []subsync.Interval
		window [floorWindow]float64
		sorted = make([]float64, 0, floorWindow)
		buf    [frameSamples * 2]byte
		n      int // frames seen
	)
	for {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break // a partial last frame is ignored
			}
			return nil, err
		}
		var sum float64
		for i := 0; i < frameSamples; i++ {
			s := float64(int16(uint16(buf[2*i]) | uint16(buf[2*i+1])<<8))
			y := lp.step(hp.step(s))
			sum += y * y
		}
		e := 10 * math.Log10(sum/frameSamples+1)
		window[n%floorWindow] = e

		cnt := min(n+1, floorWindow)
		sorted = append(sorted[:0], window[:cnt]...)
		sort.Float64s(sorted)
		floor := max(sorted[int(floorQ*float64(cnt-1))], minFloorDB)

		if e > floor+marginDB {
			start := time.Duration(n) * frameLen
			end := start + frameLen
			if k := len(raw) - 1; k >= 0 && raw[k].End == start {
				raw[k].End = end
			} else {
				raw = append(raw, subsync.Interval{Start: start, End: end})
			}
		}
		n++
	}
	out := mergeGaps(raw, hangover+1)
	kept := out[:0]
	for _, iv := range out {
		if iv.End-iv.Start >= minSpeech {
			kept = append(kept, iv)
		}
	}
	return mergeGaps(kept, mergeGap), nil
}

// mergeGaps joins neighbouring intervals that are less than gap apart.
func mergeGaps(in []subsync.Interval, gap time.Duration) []subsync.Interval {
	var out []subsync.Interval
	for _, iv := range in {
		if k := len(out) - 1; k >= 0 && iv.Start-out[k].End < gap {
			out[k].End = iv.End
		} else {
			out = append(out, iv)
		}
	}
	return out
}
