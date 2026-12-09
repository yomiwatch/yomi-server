package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/subsync"
)

const cacheFile = "speech.json"

// Source finds the speech of a video by decoding its audio with ffmpeg and
// caches the result per file version.
type Source struct {
	FFmpeg   string
	CacheDir func(fileID int64) string
}

type speechCache struct {
	Size      int64      `json:"size"`
	Mtime     int64      `json:"mtime"`
	Intervals [][2]int64 `json:"intervals"`
}

// audioTrack picks the default audio track, else the first, skipping tracks
// whose title contains "commentary".
func audioTrack(info probe.Info) (index, channels int, ok bool) {
	var first *probe.Audio
	for i := range info.Audio {
		a := &info.Audio[i]
		if strings.Contains(strings.ToLower(a.Title), "commentary") {
			continue
		}
		if a.Default {
			return a.Index, a.Channels, true
		}
		if first == nil {
			first = a
		}
	}
	if first == nil {
		return 0, 0, false
	}
	return first.Index, first.Channels, true
}

func ffmpegArgs(path string, index, channels int) []string {
	// -threads before -i applies to the decoder as well.
	args := []string{"-nostdin", "-v", "error", "-threads", "1", "-i", path, "-map", fmt.Sprintf("0:%d", index), "-vn", "-sn", "-dn"}
	if channels >= 6 {
		// Dialogue lives in the centre channel of 5.1 and 7.1 mixes.
		// Smaller layouts (2.1, quad) may have none: downmixed instead.
		args = append(args, "-af", "pan=mono|c0=FC")
	} else {
		args = append(args, "-ac", "1")
	}
	return append(args, "-ar", "16000", "-f", "s16le", "pipe:1")
}

// Speech returns the speech intervals of the video's audio, or nil, nil when
// it has no audio.
func (s Source) Speech(ctx context.Context, fileID int64, path string, info probe.Info) ([]subsync.Interval, error) {
	index, channels, ok := audioTrack(info)
	if !ok {
		return nil, nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	dir := ""
	if s.CacheDir != nil {
		dir = s.CacheDir(fileID)
	}
	size, mtime := st.Size(), st.ModTime().UnixNano()
	if dir != "" {
		if iv, ok := readCache(filepath.Join(dir, cacheFile), size, mtime); ok {
			return iv, nil
		}
	}
	iv, err := s.extract(ctx, path, index, channels)
	if err != nil {
		return nil, err
	}
	if dir != "" {
		_ = writeCache(dir, size, mtime, iv) // a cache is best effort
	}
	return iv, nil
}

func (s Source) extract(ctx context.Context, path string, index, channels int) ([]subsync.Interval, error) {
	cmd := exec.CommandContext(ctx, s.FFmpeg, ffmpegArgs(path, index, channels)...)
	cmd.WaitDelay = 2 * time.Second
	var stderr tail
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	iv, derr := Detect(out)
	if derr != nil {
		_ = out.Close()
	}
	werr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if derr != nil {
		return nil, derr
	}
	if werr != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", werr, strings.TrimSpace(stderr.String()))
	}
	return iv, nil
}

// tail keeps the last 2 KB written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(bytes.ToValidUTF8(t.b, nil)) }

func readCache(file string, size, mtime int64) ([]subsync.Interval, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var c speechCache
	if json.Unmarshal(b, &c) != nil || c.Size != size || c.Mtime != mtime {
		return nil, false
	}
	var iv []subsync.Interval
	for _, p := range c.Intervals {
		iv = append(iv, subsync.Interval{Start: time.Duration(p[0]) * time.Millisecond, End: time.Duration(p[1]) * time.Millisecond})
	}
	return iv, true
}

func writeCache(dir string, size, mtime int64, iv []subsync.Interval) error {
	c := speechCache{Size: size, Mtime: mtime, Intervals: [][2]int64{}}
	for _, i := range iv {
		c.Intervals = append(c.Intervals, [2]int64{i.Start.Milliseconds(), i.End.Milliseconds()})
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, cacheFile+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("write cache: %v %v", werr, cerr)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, cacheFile)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
