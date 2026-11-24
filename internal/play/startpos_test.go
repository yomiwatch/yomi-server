package play

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

// ffTools returns ffmpeg and ffprobe (YOMI_TEST_FFMPEG_DIR or PATH), or skips.
func ffTools(t *testing.T) (ffmpeg, ffprobe string) {
	t.Helper()
	if d := os.Getenv("YOMI_TEST_FFMPEG_DIR"); d != "" {
		return filepath.Join(d, "ffmpeg"), filepath.Join(d, "ffprobe")
	}
	a, err1 := exec.LookPath("ffmpeg")
	b, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg/ffprobe not found")
	}
	return a, b
}

type pkt struct {
	stream int
	pts    float64
	key    bool
}

// packets lists the packets of a file (or HLS playlist) in pts order per stream.
func packets(t *testing.T, ffprobe, path, streams string) ([]pkt, float64) {
	t.Helper()
	out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", streams,
		"-show_entries", "packet=stream_index,pts_time,flags:format=start_time", "-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var raw struct {
		Packets []struct {
			Stream int    `json:"stream_index"`
			PTS    string `json:"pts_time"`
			Flags  string `json:"flags"`
		} `json:"packets"`
		Format struct {
			StartTime string `json:"start_time"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		t.Fatal(err)
	}
	var ps []pkt
	for _, p := range raw.Packets {
		v, err := strconv.ParseFloat(p.PTS, 64)
		if err != nil {
			continue
		}
		ps = append(ps, pkt{p.Stream, v, strings.HasPrefix(p.Flags, "K")})
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].pts < ps[j].pts })
	start, _ := strconv.ParseFloat(raw.Format.StartTime, 64)
	return ps, start
}

// TestStreamStartMatchesRemux remuxes real files as BuildArgs does and
// checks the start position the API reports, probe.SourceKeyframe minus
// probe.OutputKeyframe: the stream time of the first video keyframe plus
// that is the keyframe's title time.
func TestStreamStartMatchesRemux(t *testing.T) {
	ffmpeg, ffprobe := ffTools(t)
	dir := t.TempDir()
	mkv := filepath.Join(dir, "src.mkv")
	gen := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=25:duration=30", "-f", "lavfi", "-i", "sine=duration=30",
		"-c:v", "libx264", "-g", "250", "-keyint_min", "250", "-sc_threshold", "0", "-c:a", "aac", mkv)
	if b, err := gen.CombinedOutput(); err != nil {
		t.Skipf("cannot make a test file (libx264?): %v: %s", err, b)
	}
	mp4, ts := filepath.Join(dir, "src.mp4"), filepath.Join(dir, "src.ts")
	for _, c := range [][]string{{"-i", mkv, "-c", "copy", mp4}, {"-i", mkv, "-c", "copy", "-output_ts_offset", "100", ts}} {
		if b, err := exec.Command(ffmpeg, append([]string{"-nostdin", "-v", "error", "-y"}, c...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v: %s", err, b)
		}
	}
	for _, src := range []string{mkv, mp4, ts} {
		srcVideo, srcStart := packets(t, ffprobe, src, "V:0")
		for _, audio := range []int{1, -1} {
			for _, at := range []float64{10, 12.3, 15, 25.5} {
				if src == ts && at == 25.5 {
					continue // no keyframe after the landing point: not a usable stream
				}
				name := fmt.Sprintf("%s audio=%d at=%v", filepath.Ext(src), audio, at)
				d := Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: audio, AudioCodec: "copy",
					SubtitleIndex: -1, SourceVideoCodec: "h264", SourceAudioCodec: "aac"}
				out := filepath.Join(dir, fmt.Sprintf("out-%s-%d-%v", filepath.Ext(src)[1:], audio, at))
				os.MkdirAll(out, 0o755)
				if b, err := exec.Command(ffmpeg, BuildArgs(src, d, at, hw.Hardware{Kind: "cpu"}, out)...).CombinedOutput(); err != nil {
					t.Errorf("%s: remux: %v: %s", name, err, b)
					continue
				}
				outVideo, _ := packets(t, ffprobe, filepath.Join(out, "index.m3u8"), "v:0")
				if len(outVideo) == 0 || !outVideo[0].key {
					t.Errorf("%s: output does not start with a keyframe", name)
					continue
				}
				// The source keyframe the output starts with: as many frames
				// from it to the end as the output has.
				i := len(srcVideo) - len(outVideo)
				if i < 0 || !srcVideo[i].key {
					t.Errorf("%s: no source keyframe for %d output frames", name, len(outVideo))
					continue
				}
				keyTitle := srcVideo[i].pts - srcStart
				k, err := probe.SourceKeyframe(context.Background(), ffprobe, src, at)
				if err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				outK, err := probe.OutputKeyframe(context.Background(), ffprobe, filepath.Join(out, "init.mp4"), filepath.Join(out, "seg0.m4s"))
				if err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				// Stream time 0 is title time k - outK, so the keyframe the
				// stream starts with must come out at its own title time.
				if got := (k - outK) + outVideo[0].pts; math.Abs(got-keyTitle) > 0.01 {
					t.Errorf("%s: source keyframe %.3f, in the stream at %.3f (really %.3f): maps to %.3f, keyframe is at title %.3f",
						name, k, outK, outVideo[0].pts, got, keyTitle)
				}
			}
		}
	}
}
