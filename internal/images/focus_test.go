package images

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sampleFace is the face photo in the testdata of the face finder's module
// (not copied into this repo); the test is skipped without it.
func sampleFace(t *testing.T) image.Image {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/esimov/pigo").Output()
	if err != nil {
		t.Skip("face finder module not found")
	}
	f, err := os.Open(filepath.Join(strings.TrimSpace(string(out)), "testdata", "sample.jpg"))
	if err != nil {
		t.Skip("no sample face")
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// backdrop is a grey w × h picture with the face, h/2 tall, centred at
// (px, py) (fractions).
func backdrop(face image.Image, w, h int, px, py float64) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	draw.Draw(g, g.Bounds(), &image.Uniform{color.Gray{Y: 90}}, image.Point{}, draw.Src)
	fh := h / 2
	fw := fh * face.Bounds().Dx() / face.Bounds().Dy()
	x0, y0 := int(px*float64(w))-fw/2, int(py*float64(h))-fh/2
	b := face.Bounds()
	for y := range fh {
		for x := range fw {
			if x0+x < 0 || x0+x >= w || y0+y < 0 || y0+y >= h {
				continue
			}
			g.Set(x0+x, y0+y, face.At(b.Min.X+x*b.Dx()/fw, b.Min.Y+y*b.Dy()/fh))
		}
	}
	return g
}

func TestFocusOfFace(t *testing.T) {
	face := sampleFace(t)
	for _, tc := range []struct {
		name   string
		px, py float64
	}{{"right", 0.8, 0.5}, {"left", 0.2, 0.4}} {
		t.Run(tc.name, func(t *testing.T) {
			g := backdrop(face, focusW, focusH, tc.px, tc.py)
			f, ok := FocusOf(g.Pix, focusW, focusH)
			if !ok || f.X < tc.px-0.1 || f.X > tc.px+0.1 || f.Y < tc.py-0.15 || f.Y > tc.py+0.15 {
				t.Errorf("focus %+v %v, want near (%v, %v)", f, ok, tc.px, tc.py)
			}
		})
	}
}

func TestFocusOfNoFace(t *testing.T) {
	g := make([]byte, focusW*focusH)
	for i := range g {
		g[i] = byte(i * 7 % 251) // texture, no face
	}
	if f, ok := FocusOf(g, focusW, focusH); ok {
		t.Errorf("focus without a face: %+v", f)
	}
	if _, ok := FocusOf(nil, focusW, focusH); ok {
		t.Error("focus without a picture")
	}
}

func TestFFmpegFocus(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	g := backdrop(sampleFace(t), 1280, 720, 0.75, 0.4)
	p := filepath.Join(t.TempDir(), "b.jpg")
	out, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(out, g, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	out.Close()
	f, ok, err := FFmpeg{Path: ff}.Focus(context.Background(), p)
	if err != nil || !ok || f.X < 0.65 || f.X > 0.85 {
		t.Errorf("focus %+v %v %v, want x near 0.75", f, ok, err)
	}
}
