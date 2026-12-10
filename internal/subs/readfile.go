package subs

import (
	"fmt"
	"io"
	"os"
)

// MaxFileSize bounds a subtitle file that is read whole: a real one is far
// smaller, and a huge file next to a video must not fill the memory.
const MaxFileSize = 16 << 20

// ReadFile reads the subtitle file at path, refusing one over MaxFileSize.
func ReadFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileSize {
		return nil, fmt.Errorf("subtitle file %s is over %d MiB", path, MaxFileSize>>20)
	}
	return b, nil
}

// FFmpegFormat is the ffmpeg demuxer for a subtitle extension (lower case,
// with dot), "" for one that is not a subtitle extension. Naming it keeps
// ffmpeg from guessing the format from the file's content.
func FFmpegFormat(ext string) string {
	switch ext {
	case ".srt":
		return "srt"
	case ".ass", ".ssa":
		return "ass"
	case ".vtt":
		return "webvtt"
	}
	return ""
}
