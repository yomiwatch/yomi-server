package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	pigo "github.com/esimov/pigo/pkg"

	"github.com/yomiwatch/yomi-server/internal/lowprio"
	"github.com/yomiwatch/yomi-server/internal/proccost"
)

// Focus is the point of a picture that should stay in view when a screen
// shows only part of it, as fractions of its width and height (0..1). The
// clients use it as the CSS object-position (or the same alignment): the
// point then lies at the same relative place on the screen, so it stays
// visible however the picture is cropped.
type Focus struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Faces are looked for in a grey copy of this size (a backdrop is 16:9).
const focusW, focusH = 640, 360

// Focuser finds the focus of an image file: ok is false when the picture
// has no clear subject (the clients then crop it as before).
type Focuser interface {
	Focus(ctx context.Context, src string) (f Focus, ok bool, err error)
}

// Focus implements Focuser: ffmpeg scales the picture to focusW × focusH
// grey (single-threaded, lowest priority) and FocusOf looks for faces.
func (f FFmpeg) Focus(ctx context.Context, src string) (Focus, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, resizeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.Path, "-nostdin", "-hide_banner", "-loglevel", "error",
		"-threads", "1", "-filter_threads", "1", "-i", src,
		"-vf", "scale="+strconv.Itoa(focusW)+":"+strconv.Itoa(focusH)+",format=gray",
		"-frames:v", "1", "-f", "rawvideo", "pipe:1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return Focus{}, false, fmt.Errorf("focus: %w", err)
	}
	lowprio.Process(cmd.Process.Pid)
	err := cmd.Wait()
	proccost.Done(ctx, cmd, start)
	if err != nil {
		return Focus{}, false, fmt.Errorf("focus: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.Len() != focusW*focusH {
		return Focus{}, false, errors.New("focus: ffmpeg gave a picture of the wrong size")
	}
	f2, ok := FocusOf(stdout.Bytes(), focusW, focusH)
	return f2, ok, nil
}

const (
	// minFaceQ: weaker detections are not faces often enough.
	minFaceQ = 8
	// Faces smaller than this share of the largest are extras: the focus is
	// on the main faces.
	mainFace = 0.6
)

var faceFinder = sync.OnceValue(pigo.UnpackCascade)

// FocusOf finds the focus of a grey picture (1 byte per pixel, w × h): the
// middle of its main faces, weighted by their size. ok is false without a
// face: nothing else tells reliably what matters in a backdrop (detail and
// colour often lie in the scenery).
func FocusOf(gray []byte, w, h int) (Focus, bool) {
	if w < 32 || h < 32 || len(gray) < w*h {
		return Focus{}, false
	}
	cp := pigo.CascadeParams{MinSize: max(h/12, 20), MaxSize: h, ShiftFactor: 0.1, ScaleFactor: 1.1,
		ImageParams: pigo.ImageParams{Pixels: gray[:w*h], Rows: h, Cols: w, Dim: w}}
	pg := faceFinder()
	var faces []pigo.Detection
	largest := 0
	for _, d := range pg.ClusterDetections(pg.RunClassifier(&cp, 0), 0.2) {
		if d.Q >= minFaceQ {
			faces = append(faces, d)
			largest = max(largest, d.Scale)
		}
	}
	var sx, sy, sw float64
	for _, d := range faces {
		if float64(d.Scale) < mainFace*float64(largest) {
			continue
		}
		wt := float64(d.Scale) * float64(d.Scale)
		sx += wt * float64(d.Col)
		sy += wt * float64(d.Row)
		sw += wt
	}
	if sw == 0 {
		return Focus{}, false
	}
	clamp := func(v float64) float64 { return min(max(v, 0), 1) }
	return Focus{X: clamp(sx / sw / float64(w)), Y: clamp(sy / sw / float64(h))}, true
}
