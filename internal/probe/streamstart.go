package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// SourceKeyframe returns the title time (presentation time, seconds from
// the start of the file) of the video keyframe a remux starts its video
// with, when ffmpeg seeks to t with -ss before -i and copies the video
// (0:V:0). t is rounded to milliseconds, as play.BuildArgs does. t <= 0
// is 0.
//
// It seeks with ffprobe to the same target as ffmpeg: t after the file's
// start time, minus 3/23 s when a stream has B-frames and the container
// does not seek on pts (ffmpeg's dts heuristic; MP4/MOV seek on pts).
// ffmpeg copies the video from the first keyframe after where that lands:
// in containers with an index (MKV, MP4) the keyframe at or before the
// target, in others (MPEG-TS) the next keyframe after about the target.
//
// Where that keyframe ends up in stream time depends on the other copied
// streams and on the ffmpeg version, so the caller measures that in the
// output (OutputKeyframe): stream time 0 is title time
// SourceKeyframe - OutputKeyframe.
func SourceKeyframe(ctx context.Context, ffprobe, path string, t float64) (float64, error) {
	if t <= 0 {
		return 0, nil
	}
	b, err := runFFprobe(ctx, ffprobe, "-v", "error",
		"-show_entries", "stream=index,codec_type,has_b_frames:stream_disposition=attached_pic:format=start_time,format_name",
		"-print_format", "json", path)
	if err != nil {
		return 0, err
	}
	var hdr struct {
		Streams []struct {
			Index       int    `json:"index"`
			CodecType   string `json:"codec_type"`
			HasBFrames  int    `json:"has_b_frames"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
		Format struct {
			StartTime  string `json:"start_time"`
			FormatName string `json:"format_name"`
		} `json:"format"`
	}
	if err := json.Unmarshal(b, &hdr); err != nil {
		return 0, fmt.Errorf("parse ffprobe output: %w", err)
	}
	video, bFrames := -1, false
	for _, s := range hdr.Streams {
		if s.CodecType == "video" && s.Disposition.AttachedPic == 0 && video < 0 {
			video = s.Index
		}
		bFrames = bFrames || s.HasBFrames > 0
	}
	if video < 0 {
		return 0, errors.New("source keyframe: no video stream")
	}
	start := 0.0
	if v, err := strconv.ParseFloat(hdr.Format.StartTime, 64); err == nil {
		start = v
	}
	targetUS := int64(math.Round(t*1000)) * 1000
	if bFrames && !seeksOnPTS(hdr.Format.FormatName) {
		targetUS -= 3 * 1000000 / 23
	}
	if targetUS < 0 {
		targetUS = 0
	}
	ts := strconv.FormatFloat(start+float64(targetUS)/1e6, 'f', 6, 64)
	// Usually the keyframe is the first video packet; otherwise look further.
	for _, n := range []int{1, 300} {
		b, err := runFFprobe(ctx, ffprobe, "-v", "error", "-select_streams", strconv.Itoa(video),
			"-show_entries", "packet=stream_index,pts_time,dts_time,flags",
			"-read_intervals", ts+"%+#"+strconv.Itoa(n), "-print_format", "json", path)
		if err != nil {
			return 0, err
		}
		pkts, err := parsePackets(b)
		if err != nil {
			return 0, err
		}
		if k, ok := firstKeyframe(pkts); ok {
			return k - start, nil
		}
	}
	return 0, errors.New("source keyframe: no keyframe found")
}

// OutputKeyframe returns the stream time (presentation time) of the first
// video keyframe of an fMP4 HLS stream, read from its init segment and
// first media segment.
func OutputKeyframe(ctx context.Context, ffprobe, initPath, segPath string) (float64, error) {
	b, err := runFFprobe(ctx, ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=stream_index,pts_time,dts_time,flags", "-read_intervals", "%+#100",
		"-print_format", "json", "concat:"+initPath+"|"+segPath)
	if err != nil {
		return 0, err
	}
	pkts, err := parsePackets(b)
	if err != nil {
		return 0, err
	}
	if k, ok := firstKeyframe(pkts); ok {
		return k, nil
	}
	return 0, errors.New("output keyframe: no keyframe in the first segment")
}

type packet struct {
	stream int
	pts    float64
	key    bool
}

func parsePackets(b []byte) ([]packet, error) {
	var raw struct {
		Packets []struct {
			Stream int    `json:"stream_index"`
			PTS    string `json:"pts_time"`
			Flags  string `json:"flags"`
		} `json:"packets"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parse ffprobe packets: %w", err)
	}
	var out []packet
	for _, p := range raw.Packets {
		v, err := strconv.ParseFloat(p.PTS, 64)
		if err != nil {
			continue
		}
		out = append(out, packet{p.Stream, v, strings.HasPrefix(p.Flags, "K")})
	}
	return out, nil
}

// firstKeyframe returns the presentation time of the first keyframe in
// file order.
func firstKeyframe(pkts []packet) (float64, bool) {
	for _, p := range pkts {
		if p.key {
			return p.pts, true
		}
	}
	return 0, false
}

// seeksOnPTS reports whether ffmpeg's demuxer for formatName seeks on pts
// (AVFMT_SEEK_TO_PTS), so ffmpeg skips its dts heuristic.
func seeksOnPTS(formatName string) bool {
	return strings.Contains(formatName, "mov") || strings.Contains(formatName, "mp4")
}

func runFFprobe(ctx context.Context, ffprobe string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, ffprobe, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("ffprobe: %w", ctx.Err())
		}
		return nil, fmt.Errorf("ffprobe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// Starts runs SourceKeyframe and OutputKeyframe with one ffprobe binary.
type Starts struct{ FFprobe string }

// SourceKeyframe calls SourceKeyframe.
func (s Starts) SourceKeyframe(ctx context.Context, path string, t float64) (float64, error) {
	return SourceKeyframe(ctx, s.FFprobe, path, t)
}

// OutputKeyframe calls OutputKeyframe.
func (s Starts) OutputKeyframe(ctx context.Context, initPath, segPath string) (float64, error) {
	return OutputKeyframe(ctx, s.FFprobe, initPath, segPath)
}
