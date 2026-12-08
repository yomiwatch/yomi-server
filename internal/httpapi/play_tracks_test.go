package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/catalog"
)

func TestPlayResolvesLeftOutTracks(t *testing.T) {
	e := newEnv(t)
	_, sesTok, profID := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	// probeH264: audio 1 (nld, default); subtitles 2 (nld text), 3 (eng image).
	if _, err := e.db.Exec(`UPDATE profiles SET subtitle_mode = 'always', subtitle_language = 'nl' WHERE id = ?`, profID); err != nil {
		t.Fatal(err)
	}
	start := func(fields string) int {
		t.Helper()
		body := `{"itemId":` + itoa(item) + `,"startSeconds":0` + fields + `}`
		w := e.do(e.h, "POST", "/api/v1/play", json.RawMessage(body), withBearer(sesTok))
		if w.Code != http.StatusOK {
			return w.Code
		}
		d := e.player.lastCall(t).d
		if d.AudioIndex != 1 {
			t.Fatalf("%s: audio = %d", fields, d.AudioIndex)
		}
		return 1000 + d.SubtitleIndex
	}

	if got := start(``); got != 1002 {
		t.Fatalf("absent: subtitle = %d", got-1000)
	}
	// SDK v0.1.0: null for both = today's behaviour, no subtitles.
	if got := start(`,"audioIndex":null,"subtitleIndex":null`); got != 999 {
		t.Fatalf("null: subtitle = %d", got-1000)
	}
	if got := start(`,"subtitleIndex":-1`); got != 999 {
		t.Fatalf("-1: subtitle = %d", got-1000)
	}
	// An explicit index wins over a per-title choice.
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/items/"+itoa(item)+"/track-choice",
		map[string]any{"audioLanguage": "", "subtitleLanguage": "nl"}, withBearer(sesTok)), http.StatusNoContent)
	if got := start(`,"subtitleIndex":3`); got != 1003 {
		t.Fatalf("explicit: subtitle = %d", got-1000)
	}
	if got := start(`,"subtitleIndex":"x"`); got != http.StatusBadRequest {
		t.Fatalf("string = %d", got)
	}
	w := e.do(e.h, "POST", "/api/v1/play", json.RawMessage(`{"itemId":`+itoa(item)+`,"audioIndex":1.5}`), withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_track_index")
}

func TestPlayResolvesProfileAudioLanguage(t *testing.T) {
	e := newEnv(t)
	_, sesTok, profID := e.tvSession()
	// probeEpisode2: audio 1 (jpn, default), 2 (eng).
	item, _ := e.movie("Alpha", probeEpisode2, "")
	if _, err := e.db.Exec(`UPDATE profiles SET audio_language = 'en' WHERE id = ?`, profID); err != nil {
		t.Fatal(err)
	}
	if got := e.tracks(sesTok, item); !sameTracks(got, 2, nil, "profile") {
		t.Fatalf("detail tracks = %+v", got)
	}
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": 0}, withBearer(sesTok)), http.StatusOK)
	if d := e.player.lastCall(t).d; d.AudioIndex != 2 || d.SubtitleIndex != -1 {
		t.Fatalf("play: audio = %d, subtitle = %d", d.AudioIndex, d.SubtitleIndex)
	}
}

func TestPlayResolvesExternalSubtitle(t *testing.T) {
	e := newEnv(t)
	_, sesTok, profID := e.tvSession()
	// probeH264 has Dutch and English subtitles; French comes only as an external file.
	item, fileID := e.movie("Alpha", probeH264, "")
	id := e.addSub(fileID, "download", "/media/movies/Alpha.fr.srt", "fr", "in_sync", 0)
	e.recordSubCalls()
	if _, err := e.db.Exec(`UPDATE profiles SET subtitle_mode = 'always', subtitle_language = 'fr' WHERE id = ?`, profID); err != nil {
		t.Fatal(err)
	}
	idx := catalog.ExternalBase + int(id)
	if got := e.tracks(sesTok, item); !sameTracks(got, 1, intp(idx), "profile") {
		t.Fatalf("detail tracks = %+v", got)
	}
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": 0}, withBearer(sesTok)), http.StatusOK)
	if d := e.player.lastCall(t).d; d.AudioIndex != 1 || d.SubtitleIndex != idx {
		t.Fatalf("play: audio = %d, subtitle = %d", d.AudioIndex, d.SubtitleIndex)
	}
}
