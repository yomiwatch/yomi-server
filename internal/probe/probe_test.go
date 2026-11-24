package probe

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, name string) Info {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	info, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestParseH264AACSRT(t *testing.T) {
	info := load(t, "h264_aac_srt.json")
	if info.Container != "matroska,webm" || info.DurationS != 5400.512 || info.BitRate != 5925000 {
		t.Fatalf("format: %+v", info)
	}
	wantV := Video{Codec: "h264", Profile: "High", Level: 41, Width: 1920, Height: 1080, BitDepth: 8, FPS: 24000.0 / 1001}
	if info.Video != wantV {
		t.Fatalf("video: %+v", info.Video)
	}
	wantA := []Audio{
		{Index: 1, Codec: "aac", Profile: "LC", Language: "eng", Title: "Stereo", Channels: 2, Default: true},
		{Index: 2, Codec: "aac", Profile: "LC", Language: "jpn", Channels: 6},
	}
	if !reflect.DeepEqual(info.Audio, wantA) {
		t.Fatalf("audio: %+v", info.Audio)
	}
	wantS := []Subtitle{
		{Index: 3, Codec: "subrip", Language: "nld", Title: "Forced", Forced: true},
		{Index: 4, Codec: "subrip", Default: true},
	}
	if !reflect.DeepEqual(info.Subtitles, wantS) {
		t.Fatalf("subs: %+v", info.Subtitles)
	}
}

func TestParseHEVCHDR10(t *testing.T) {
	info := load(t, "hevc_hdr10_truehd_pgs.json")
	v := info.Video
	if v.Codec != "hevc" || v.Profile != "Main 10" || v.BitDepth != 10 || v.HDR != "hdr10" || v.Width != 3840 || v.Level != 153 {
		t.Fatalf("video: %+v", v)
	}
	if len(info.Audio) != 3 {
		t.Fatalf("audio: %+v", info.Audio)
	}
	if a := info.Audio[0]; a.Codec != "truehd" || a.Channels != 8 || !a.Default {
		t.Fatalf("truehd: %+v", a)
	}
	if info.Audio[1].Profile != "DTS-HD MA" || info.Audio[2].Profile != "DTS:X" {
		t.Fatalf("dts: %+v", info.Audio)
	}
	if len(info.Subtitles) != 1 || !info.Subtitles[0].Image || info.Subtitles[0].Index != 5 {
		t.Fatalf("subs: %+v", info.Subtitles)
	}
}

func TestParseDolbyVision(t *testing.T) {
	if hdr := load(t, "dolby_vision_p8.json").Video.HDR; hdr != "dv-hdr10" {
		t.Fatalf("p8.1: %q", hdr)
	}
	if hdr := load(t, "dolby_vision_p5.json").Video.HDR; hdr != "dv" {
		t.Fatalf("p5: %q", hdr)
	}
}

func TestParseAV1(t *testing.T) {
	info := load(t, "av1.json")
	if info.Video.Codec != "av1" || info.Video.BitDepth != 10 || info.Video.HDR != "" || info.Video.FPS != 30 {
		t.Fatalf("video: %+v", info.Video)
	}
	if info.DurationS != 120.25 || len(info.Audio) != 1 || info.Audio[0].Codec != "opus" {
		t.Fatalf("info: %+v", info)
	}
}

func TestParseHLG(t *testing.T) {
	info, err := Parse([]byte(`{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","color_transfer":"arib-std-b67","pix_fmt":"yuv420p10le"}],"format":{}}`))
	if err != nil || info.Video.HDR != "hlg" {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestParseInvalid(t *testing.T) {
	if _, err := Parse([]byte("not json")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestRunMissingBinary(t *testing.T) {
	if _, _, err := Run(context.Background(), "/does/not/exist/ffprobe", "x.mkv"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestRunTimeout(t *testing.T) {
	old := timeout
	timeout = 100 * time.Millisecond
	defer func() { timeout = old }()
	script := filepath.Join(t.TempDir(), "slow.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, err := Run(context.Background(), script, "x.mkv")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("process not stopped in time")
	}
}

func TestRunIntegration(t *testing.T) {
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg/ffprobe not found")
	}
	out := filepath.Join(t.TempDir(), "t.mkv")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=1",
		"-f", "lavfi", "-i", "sine=duration=1", "-c:v", "libx264", "-c:a", "aac", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
	info, raw, err := Run(context.Background(), ffprobe, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("no raw JSON")
	}
	if info.Video.Codec != "h264" || info.Video.Width != 320 || info.Video.Height != 240 || info.Video.FPS != 25 {
		t.Fatalf("video: %+v", info.Video)
	}
	if len(info.Audio) != 1 || info.Audio[0].Codec != "aac" {
		t.Fatalf("audio: %+v", info.Audio)
	}
	if info.DurationS < 0.9 || info.DurationS > 1.5 || !strings.Contains(info.Container, "matroska") {
		t.Fatalf("info: %+v", info)
	}
}

func TestKeyframeAtIntegration(t *testing.T) {
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg/ffprobe not found")
	}
	// Keyframes every 10 s (25 fps, GOP 250).
	out := filepath.Join(t.TempDir(), "k.mkv")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=25:duration=30",
		"-f", "lavfi", "-i", "sine=duration=30", "-c:v", "libx264", "-g", "250", "-keyint_min", "250",
		"-sc_threshold", "0", "-c:a", "aac", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
	mp4 := filepath.Join(t.TempDir(), "k.mp4")
	if b, err := exec.Command(ffmpeg, "-v", "error", "-i", out, "-c", "copy", mp4).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
	// What ffmpeg -ss <at> -i <file> -c copy really does (checked by hand
	// with ffmpeg 9 and jellyfin-ffmpeg 7):
	// with B-frames ffmpeg seeks 3/23 s earlier in containers that do not
	// seek on pts (MKV), so -ss 10 lands on the keyframe at 0 there.
	for _, c := range []struct {
		file     string
		at, want float64
	}{
		{out, 0, 0}, {out, 5, 0}, {out, 10, 0}, {out, 10.2, 10}, {out, 15, 10}, {out, 25.5, 20},
		{mp4, 10.1, 10}, {mp4, 9.9, 0}, {mp4, 15, 10},
	} {
		got, err := KeyframeAt(context.Background(), ffprobe, c.file, c.at)
		if err != nil {
			t.Fatalf("%s at %v: %v", filepath.Ext(c.file), c.at, err)
		}
		// Some ffmpeg builds give the audio a priming offset (start time
		// -0.023): the keyframe is then that much after the file's start.
		if math.Abs(got-c.want) > 0.05 {
			t.Errorf("%s: KeyframeAt(%v) = %v, want %v", filepath.Ext(c.file), c.at, got, c.want)
		}
	}
}

func TestParseKeyframe(t *testing.T) {
	for _, c := range []struct {
		name, json string
		want       float64
		ok         bool
	}{
		{"first packet key", `{"packets":[{"pts_time":"10.000000","flags":"K__"}],"format":{"start_time":"0.000000"}}`, 10, true},
		{"start time subtracted", `{"packets":[{"pts_time":"111.400000","flags":"K__"}],"format":{"start_time":"101.400000"}}`, 10, true},
		{"skips non-key packets", `{"packets":[{"pts_time":"5.0","flags":"___"},{"pts_time":"6.0","flags":"K_"}],"format":{"start_time":"0"}}`, 6, true},
		{"dts when pts missing", `{"packets":[{"dts_time":"4.0","flags":"K"}],"format":{}}`, 4, true},
		{"never negative", `{"packets":[{"pts_time":"0.9","flags":"K"}],"format":{"start_time":"1.0"}}`, 0, true},
		{"no keyframe", `{"packets":[{"pts_time":"5.0","flags":"_"}],"format":{}}`, 0, false},
		{"no packets", `{"format":{}}`, 0, false},
	} {
		got, ok, err := parseKeyframe([]byte(c.json))
		if err != nil || ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: got %v %v %v, want %v %v", c.name, got, ok, err, c.want, c.ok)
		}
	}
}
