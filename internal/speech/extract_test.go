package speech

import (
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

func TestAudioTrackChoice(t *testing.T) {
	info := probe.Info{Audio: []probe.Audio{
		{Index: 1, Channels: 2},
		{Index: 2, Channels: 6, Default: true},
	}}
	if i, c, ok := AudioTrack(info); !ok || i != 2 || c != 6 {
		t.Errorf("default: got %d %d %v", i, c, ok)
	}
	info = probe.Info{Audio: []probe.Audio{
		{Index: 1, Channels: 2, Default: true, Title: "Director's Commentary"},
		{Index: 2, Channels: 1},
	}}
	if i, _, ok := AudioTrack(info); !ok || i != 2 {
		t.Errorf("commentary: got %d %v", i, ok)
	}
	if _, _, ok := AudioTrack(probe.Info{}); ok {
		t.Error("no audio: want ok false")
	}
}

func TestFFmpegArgs(t *testing.T) {
	joined := func(a []string) string { return strings.Join(a, " ") }
	var all []string
	// Up to 5 channels (stereo, 2.1, quad): no centre channel to rely on.
	for _, ch := range []int{1, 2, 3, 4, 5} {
		s := joined(ffmpegArgs("/v.mkv", 3, ch))
		if !strings.Contains(s, "-ac 1") || strings.Contains(s, "pan=") {
			t.Errorf("%d channels: %s", ch, s)
		}
		all = append(all, s)
	}
	// 5.1 and 7.1: dialogue in the centre channel.
	for _, ch := range []int{6, 8} {
		s := joined(ffmpegArgs("/v.mkv", 3, ch))
		if !strings.Contains(s, "-af pan=mono|c0=FC") || strings.Contains(s, "-ac 1") {
			t.Errorf("%d channels: %s", ch, s)
		}
		all = append(all, s)
	}
	for _, s := range all {
		// -threads before -i limits the decoder too.
		if !strings.Contains(s, "-threads 1 -i /v.mkv") || !strings.Contains(s, "-map 0:3 -vn -sn -dn") || !strings.Contains(s, "-ar 16000 -f s16le pipe:1") {
			t.Errorf("args: %s", s)
		}
	}
}

// writePCM writes quiet noise with a loud burst in the middle.
func writePCM(t *testing.T, path string) {
	t.Helper()
	rng := rand.New(rand.NewSource(1))
	var b []byte
	for s := 0; s < 8*sampleRate; s++ {
		amp := 20.0
		if s >= 3*sampleRate && s < 5*sampleRate {
			amp = 8000
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16((rng.Float64()*2-1)*amp)))
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeFFmpeg(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake ffmpeg")
	}
	p := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSpeechCacheKeyedOnSizeAndMtime(t *testing.T) {
	dir := t.TempDir()
	pcm := filepath.Join(dir, "audio.pcm")
	writePCM(t, pcm)
	calls := filepath.Join(dir, "calls")
	ff := fakeFFmpeg(t, "echo \"$@\" >> '"+calls+"'\ncat '"+pcm+"'\n")
	video := filepath.Join(dir, "v.mkv")
	if err := os.WriteFile(video, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "cache")
	src := Source{FFmpeg: ff, CacheDir: func(int64) string { return cache }}
	info := probe.Info{Audio: []probe.Audio{{Index: 1, Channels: 2}}}
	count := func() int {
		b, _ := os.ReadFile(calls)
		return strings.Count(string(b), "\n")
	}

	first, err := src.Speech(context.Background(), 7, video, info)
	if err != nil || len(first) == 0 {
		t.Fatalf("first: %v %v", first, err)
	}
	if _, err := os.Stat(filepath.Join(cache, "speech.json")); err != nil {
		t.Fatal(err)
	}
	second, err := src.Speech(context.Background(), 7, video, info)
	if err != nil || count() != 1 || !reflect.DeepEqual(first, second) {
		t.Fatalf("second: calls=%d err=%v %v vs %v", count(), err, first, second)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(video, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Speech(context.Background(), 7, video, info); err != nil || count() != 2 {
		t.Fatalf("after touch: calls=%d err=%v", count(), err)
	}
	// No audio: nil, nil, no ffmpeg.
	if iv, err := src.Speech(context.Background(), 7, video, probe.Info{}); iv != nil || err != nil || count() != 2 {
		t.Fatalf("no audio: %v %v", iv, err)
	}
}

func TestExtractSpeechCancels(t *testing.T) {
	dir := t.TempDir()
	ff := fakeFFmpeg(t, "exec sleep 30\n")
	video := filepath.Join(dir, "v.mkv")
	if err := os.WriteFile(video, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "cache")
	src := Source{FFmpeg: ff, CacheDir: func(int64) string { return cache }}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err := src.Speech(ctx, 1, video, probe.Info{Audio: []probe.Audio{{Index: 0, Channels: 2}}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	if _, err := os.Stat(filepath.Join(cache, "speech.json")); err == nil {
		t.Error("cache file written")
	}
}
