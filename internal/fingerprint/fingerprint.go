// Package fingerprint makes Chromaprint fingerprints of a video's audio with
// ffmpeg, cached per file version.
package fingerprint

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/lowprio"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/speech"
)

// Step is the duration in seconds of one fingerprint value.
const Step = 4096.0 / 3 / 11025

// DirName is the name of the folder under the config folder that holds the
// fingerprint caches, one subfolder per file.
const DirName = "fingerprints"

// Dir is Yomi's folder for the fingerprint cache of one file, under the
// config folder.
func Dir(configDir string, fileID int64) string {
	return filepath.Join(configDir, DirName, strconv.FormatInt(fileID, 10))
}

const cacheFile = "fingerprint.bin"

// Available reports whether ffmpeg has the chromaprint muxer.
func Available(ctx context.Context, ffmpeg string) bool {
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-muxers").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == "chromaprint" {
			return true
		}
	}
	return false
}

// Source fingerprints the audio of videos, one ffmpeg at a time per call, at
// the lowest priority.
type Source struct {
	FFmpeg   string
	CacheDir func(fileID int64) string
}

func ffmpegArgs(path string, index int) []string {
	return []string{"-nostdin", "-v", "error", "-threads", "1", "-i", path, "-map", fmt.Sprintf("0:%d", index),
		"-vn", "-sn", "-dn", "-ac", "1", "-c:a", "pcm_s16le", "-f", "chromaprint", "-fp_format", "raw", "pipe:1"}
}

// Print returns the fingerprint of the video's audio, or nil, nil when it has
// no audio.
func (s Source) Print(ctx context.Context, fileID int64, path string, info probe.Info) ([]uint32, error) {
	index, _, ok := speech.AudioTrack(info)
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
		if v, ok := readCache(filepath.Join(dir, cacheFile), size, mtime); ok {
			return v, nil
		}
	}
	v, err := s.extract(ctx, path, index)
	if err != nil {
		return nil, err
	}
	if dir != "" {
		_ = writeCache(dir, size, mtime, v) // a cache is best effort
	}
	return v, nil
}

func (s Source) extract(ctx context.Context, path string, index int) ([]uint32, error) {
	cmd := exec.CommandContext(ctx, s.FFmpeg, ffmpegArgs(path, index)...)
	cmd.WaitDelay = 2 * time.Second
	var stderr speech.Tail
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	lowprio.Process(cmd.Process.Pid)
	b, rerr := io.ReadAll(out)
	if rerr != nil {
		_ = out.Close()
	}
	werr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rerr != nil {
		return nil, rerr
	}
	if werr != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", werr, strings.TrimSpace(stderr.String()))
	}
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("ffmpeg: fingerprint of %d bytes", len(b))
	}
	v := make([]uint32, len(b)/4)
	for i := range v {
		v[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return v, nil
}

func readCache(file string, size, mtime int64) ([]uint32, bool) {
	b, err := os.ReadFile(file)
	if err != nil || len(b) < 16 || (len(b)-16)%4 != 0 {
		return nil, false
	}
	if int64(binary.LittleEndian.Uint64(b)) != size || int64(binary.LittleEndian.Uint64(b[8:])) != mtime {
		return nil, false
	}
	v := make([]uint32, (len(b)-16)/4)
	for i := range v {
		v[i] = binary.LittleEndian.Uint32(b[16+4*i:])
	}
	return v, true
}

func writeCache(dir string, size, mtime int64, v []uint32) error {
	b := make([]byte, 16+4*len(v))
	binary.LittleEndian.PutUint64(b, uint64(size))
	binary.LittleEndian.PutUint64(b[8:], uint64(mtime))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[16+4*i:], x)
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
