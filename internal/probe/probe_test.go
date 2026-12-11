package probe

import (
	"context"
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

func TestParsePacketsAndFirstKeyframe(t *testing.T) {
	pkts, err := parsePackets([]byte(`{"packets":[
		{"stream_index":0,"pts_time":"10.5","dts_time":"10.4","flags":"___"},
		{"stream_index":0,"pts_time":"N/A","flags":"K__"},
		{"stream_index":0,"pts_time":"12.0","dts_time":"11.92","flags":"K__"}]}`))
	if err != nil || len(pkts) != 2 {
		t.Fatalf("packets %v %v", pkts, err)
	}
	if v, ok := firstKeyframe(pkts); !ok || v != 12.0 {
		t.Errorf("first keyframe = %v %v", v, ok)
	}
	if _, ok := firstKeyframe(pkts[:1]); ok {
		t.Error("keyframe found without one")
	}
}

func TestParseChapters(t *testing.T) {
	info, err := Parse([]byte(`{"streams":[],"format":{},"chapters":[{"start_time":"0.000","end_time":"62.5","tags":{"title":"Intro"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Chapter{{StartS: 0, EndS: 62.5, Title: "Intro"}}
	if !reflect.DeepEqual(info.Chapters, want) {
		t.Fatalf("Chapters = %+v, want %+v", info.Chapters, want)
	}
}

func TestHasChapterInfo(t *testing.T) {
	for _, c := range []struct {
		json string
		want bool
	}{
		{`{"streams":[],"chapters":[{"start_time":"0","end_time":"1"}]}`, true},
		{`{"streams":[]}`, false},
		{`{"chapters":[]}`, true},
		{`not json`, false},
	} {
		if got := HasChapterInfo([]byte(c.json)); got != c.want {
			t.Errorf("HasChapterInfo(%s) = %v, want %v", c.json, got, c.want)
		}
	}
}

func TestRunChapters(t *testing.T) {
	script := filepath.Join(t.TempDir(), "ffprobe.sh")
	body := "#!/bin/sh\necho '{\"chapters\":[{\"start_time\":\"1.5\",\"end_time\":\"9\",\"tags\":{\"title\":\"Credits\"}}]}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := RunChapters(context.Background(), script, "x.mkv")
	if err != nil {
		t.Fatal(err)
	}
	want := []Chapter{{StartS: 1.5, EndS: 9, Title: "Credits"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
