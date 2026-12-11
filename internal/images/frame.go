package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/lowprio"
)

// FrameWidth is the widest frame Frame writes (the still variant is 960).
const FrameWidth = 1920

// frameWindow is how many seconds from the start position Frame looks at.
const frameWindow = 30

const frameTimeout = 2 * time.Minute

// ErrNoFrame means the video gave no frame at that position (e.g. it is
// shorter, or has no keyframe after it).
var ErrNoFrame = errors.New("no frame at that position")

// Frame writes a JPEG of video to dst: the most representative keyframe
// (ffmpeg's thumbnail filter, which passes over fades and black frames) of
// the frameWindow seconds from at, at most FrameWidth wide. Only keyframes
// are decoded, single-threaded at the lowest CPU priority. prefilter (e.g.
// tone mapping) runs on the scaled frames; "" for none.
func (f FFmpeg) Frame(ctx context.Context, video string, at float64, prefilter, dst string) error {
	ctx, cancel := context.WithTimeout(ctx, frameTimeout)
	defer cancel()
	vf := []string{"scale='min(iw," + strconv.Itoa(FrameWidth) + ")':-2"}
	if prefilter != "" {
		vf = append(vf, prefilter)
	}
	vf = append(vf, "thumbnail=10", "format=yuvj420p")
	cmd := exec.CommandContext(ctx, f.Path, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-threads", "1", "-filter_threads", "1", "-skip_frame", "nokey",
		"-ss", strconv.FormatFloat(at, 'f', 3, 64), "-t", strconv.Itoa(frameWindow), "-i", video,
		"-map", "0:v:0", "-vf", strings.Join(vf, ","), "-frames:v", "1", "-fps_mode", "passthrough",
		"-c:v", "mjpeg", "-q:v", "3", "-update", "1", "-f", "image2", dst)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("grab frame: %w", err)
	}
	lowprio.Process(cmd.Process.Pid)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("grab frame: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if fi, err := os.Stat(dst); err != nil || fi.Size() == 0 {
		return ErrNoFrame
	}
	return nil
}

// Create stores a new image that write puts at the path it is given (a
// temporary file in the store with extension ext, e.g. ".jpg") and returns
// its key. Like Fetch it makes no resized versions.
func (s *Store) Create(ext string, write func(dst string) error) (string, error) {
	if !validExt(ext) {
		return "", fmt.Errorf("store image: unknown extension %q", ext)
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", fmt.Errorf("create image folder: %w", err)
	}
	key, err := newKey()
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*"+ext)
	if err != nil {
		return "", fmt.Errorf("store image: %w", err)
	}
	tmp.Close()
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := write(tmp.Name()); err != nil {
		return "", err
	}
	if fi, err := os.Stat(tmp.Name()); err != nil {
		return "", fmt.Errorf("store image: %w", err)
	} else if fi.Size() > maxSize {
		return "", ErrTooLarge
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.Dir, key+ext)); err != nil {
		return "", fmt.Errorf("store image: %w", err)
	}
	return key, nil
}

func validExt(ext string) bool {
	for _, e := range exts {
		if e == ext {
			return true
		}
	}
	return false
}
