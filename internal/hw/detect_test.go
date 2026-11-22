package hw

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/db"
)

type fake struct {
	encoders, filters string
	// trial output per encoder; missing = trial fails
	trials map[string]string
}

func (f fake) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	j := strings.Join(args, " ")
	switch {
	case strings.Contains(j, "-encoders"):
		return []byte(f.encoders), nil
	case strings.Contains(j, "-filters"):
		return []byte(f.filters), nil
	}
	for enc, out := range f.trials {
		if strings.Contains(j, "-c:v "+enc+" ") || strings.HasSuffix(j, "-c:v "+enc+" -f null -") {
			return []byte(out), nil
		}
	}
	return []byte("error"), errors.New("exit status 1")
}

func detect(f fake, dev bool) Hardware {
	return Detect(context.Background(), "ffmpeg", f.run, Options{DeviceExists: func(string) bool { return dev }})
}

const allEnc = " V....D h264_vaapi\n V....D hevc_vaapi\n V....D h264_qsv\n V....D hevc_qsv\n V....D h264_nvenc\n V....D hevc_nvenc\n V....D libx264\n V....D libx265\n"

func TestVAAPISuccess(t *testing.T) {
	h := detect(fake{encoders: allEnc, filters: " tonemap_vaapi", trials: map[string]string{
		"h264_vaapi": "frame=1 speed=1.5x\nframe=60 speed=2.3x\n",
		"hevc_vaapi": "speed=1x",
	}}, true)
	if h.Kind != "vaapi" || !h.H264 || !h.HEVC || !h.Tonemap || h.Speed4K != 2.3 || h.Device != "/dev/dri/renderD128" {
		t.Fatalf("%+v", h)
	}
}

func TestVAAPIFailsFallsToQSV(t *testing.T) {
	h := detect(fake{encoders: allEnc, filters: "", trials: map[string]string{"h264_qsv": "speed=3x"}}, true)
	if h.Kind != "qsv" || !h.H264 || h.HEVC || h.Tonemap || h.Speed4K != 3 {
		t.Fatalf("%+v", h)
	}
}

func TestNVENC(t *testing.T) {
	h := detect(fake{encoders: allEnc, filters: " libplacebo", trials: map[string]string{"h264_nvenc": "speed=N/A", "hevc_nvenc": "x"}}, false)
	if h.Kind != "nvenc" || h.Device != "" || !h.HEVC || !h.Tonemap || h.Speed4K != 0 {
		t.Fatalf("%+v", h)
	}
}

func TestCPUFallback(t *testing.T) {
	h := detect(fake{encoders: " V libx264\n V libx265\n", filters: " zscale\n tonemap\n", trials: map[string]string{"libx264": "speed=0.8x"}}, true)
	if h.Kind != "cpu" || !h.H264 || !h.HEVC || !h.Tonemap || h.Speed4K != 0.8 {
		t.Fatalf("%+v", h)
	}
	h = detect(fake{encoders: "", filters: " zscale"}, true)
	if h.Kind != "cpu" || h.H264 || h.HEVC || h.Tonemap {
		t.Fatalf("%+v", h)
	}
}

func TestParseSpeed(t *testing.T) {
	if got := parseSpeed("speed=1.0x\nspeed= 4.25x \n"); got != 4.25 {
		t.Fatal(got)
	}
	if parseSpeed("speed=N/A") != 0 || parseSpeed("") != 0 {
		t.Fatal("expected 0")
	}
}

func TestSaveLoad(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	if _, ok, err := Load(ctx, d); ok || err != nil {
		t.Fatal(ok, err)
	}
	want := Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true, Tonemap: true, Speed4K: 2.3}
	if err := Save(ctx, d, want); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, d, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(ctx, d)
	if err != nil || !ok || got != want {
		t.Fatal(got, ok, err)
	}
}

// BuildArgs tone maps on QSV with vpp_qsv (tonemap since ffmpeg 6), not with tonemap_vaapi.
func TestQSVTonemapNeedsVppQSV(t *testing.T) {
	trials := map[string]string{"h264_qsv": "speed=3x"}
	if h := detect(fake{encoders: allEnc, filters: " vpp_qsv", trials: trials}, true); h.Kind != "qsv" || !h.Tonemap {
		t.Fatalf("with vpp_qsv: %+v", h)
	}
	if h := detect(fake{encoders: allEnc, filters: " tonemap_vaapi", trials: trials}, true); h.Kind != "qsv" || h.Tonemap {
		t.Fatalf("only tonemap_vaapi: %+v", h)
	}
}
