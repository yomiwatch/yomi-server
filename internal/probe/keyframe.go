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

const keyframeTimeout = 10 * time.Second

// KeyframeAt returns the title time (seconds from the start of the file)
// of the video keyframe where ffmpeg starts when it seeks to t with -ss
// before -i and copies the video. t is rounded to milliseconds, as
// play.BuildArgs does. t <= 0 is 0.
//
// It seeks with ffprobe to the same target as ffmpeg: t after the file's
// start time, minus 3/23 s when a stream has B-frames and the container
// does not seek on pts (ffmpeg's dts heuristic; MP4/MOV seek on pts).
// Containers with an index (MKV, MP4) then land on the keyframe at or
// before the target, which is the first packet read. Others (MPEG-TS)
// land on any packet and ffmpeg starts at the next keyframe, so a second,
// longer read looks for it.
func KeyframeAt(ctx context.Context, ffprobe, path string, t float64) (float64, error) {
	if t <= 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, keyframeTimeout)
	defer cancel()
	b, err := runFFprobe(ctx, ffprobe, "-v", "error", "-show_entries", "stream=has_b_frames:format=start_time,format_name",
		"-print_format", "json", path)
	if err != nil {
		return 0, err
	}
	var hdr struct {
		Streams []struct {
			HasBFrames int `json:"has_b_frames"`
		} `json:"streams"`
		Format struct {
			StartTime  string `json:"start_time"`
			FormatName string `json:"format_name"`
		} `json:"format"`
	}
	if err := json.Unmarshal(b, &hdr); err != nil {
		return 0, fmt.Errorf("parse ffprobe output: %w", err)
	}
	startUS := int64(0)
	if v, err := strconv.ParseFloat(hdr.Format.StartTime, 64); err == nil {
		startUS = int64(math.Round(v * 1e6))
	}
	targetUS := int64(math.Round(t*1000)) * 1000
	if !seeksOnPTS(hdr.Format.FormatName) {
		for _, s := range hdr.Streams {
			if s.HasBFrames > 0 {
				targetUS -= 3 * 1000000 / 23
				break
			}
		}
	}
	if targetUS <= 0 {
		return 0, nil
	}
	ts := strconv.FormatFloat(float64(startUS+targetUS)/1e6, 'f', 6, 64)
	for _, n := range []int{1, 250} {
		b, err := runFFprobe(ctx, ffprobe, "-v", "error", "-select_streams", "V:0",
			"-show_entries", "format=start_time:packet=pts_time,dts_time,flags",
			"-read_intervals", ts+"%+#"+strconv.Itoa(n), "-print_format", "json", path)
		if err != nil {
			return 0, err
		}
		k, ok, err := parseKeyframe(b)
		if err != nil {
			return 0, err
		}
		if ok {
			return k, nil
		}
	}
	return 0, errors.New("ffprobe keyframe: no keyframe found")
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
			return nil, fmt.Errorf("ffprobe keyframe: %w", ctx.Err())
		}
		return nil, fmt.Errorf("ffprobe keyframe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// parseKeyframe returns the time of the first keyframe packet in ffprobe's
// JSON, relative to the format's start time (never negative).
func parseKeyframe(b []byte) (float64, bool, error) {
	var raw struct {
		Packets []struct {
			PTS   string `json:"pts_time"`
			DTS   string `json:"dts_time"`
			Flags string `json:"flags"`
		} `json:"packets"`
		Format struct {
			StartTime string `json:"start_time"`
		} `json:"format"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return 0, false, fmt.Errorf("parse ffprobe keyframe output: %w", err)
	}
	start, err := strconv.ParseFloat(raw.Format.StartTime, 64)
	if err != nil {
		start = 0
	}
	for _, p := range raw.Packets {
		if !strings.HasPrefix(p.Flags, "K") {
			continue
		}
		v, err := strconv.ParseFloat(p.PTS, 64)
		if err != nil {
			if v, err = strconv.ParseFloat(p.DTS, 64); err != nil {
				continue
			}
		}
		return max(v-start, 0), true, nil
	}
	return 0, false, nil
}
