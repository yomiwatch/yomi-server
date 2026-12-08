package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

// Episode 2 numbers its tracks differently from episode 1 (probeH264):
// Japanese audio first, English second; Dutch and English text subtitles.
const probeEpisode2 = `{"format":{"format_name":"matroska,webm","duration":"1500.0"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2,"tags":{"language":"jpn"},"disposition":{"default":1}},
{"index":2,"codec_type":"audio","codec_name":"aac","channels":2,"tags":{"language":"eng"}},
{"index":3,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"nld"}},
{"index":4,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng"}}]}`

type tracksResp struct {
	AudioIndex    int    `json:"audioIndex"`
	SubtitleIndex *int   `json:"subtitleIndex"`
	Source        string `json:"source"`
}

func (e *env) tracks(sesTok string, id int64) *tracksResp {
	e.t.Helper()
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(id), nil, withBearer(sesTok))
	wantStatus(e.t, w, http.StatusOK)
	var body struct {
		Tracks *tracksResp `json:"tracks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		e.t.Fatal(err)
	}
	return body.Tracks
}

func intp(n int) *int { return &n }

func sameTracks(a *tracksResp, audio int, sub *int, source string) bool {
	if a == nil || a.AudioIndex != audio || a.Source != source {
		return false
	}
	if a.SubtitleIndex == nil || sub == nil {
		return a.SubtitleIndex == nil && sub == nil
	}
	return *a.SubtitleIndex == *sub
}

func TestTrackChoice(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	series, season, ep1 := e.series("Show")
	ep2, _ := e.addEpisode(season, 1, 2, "Episode 2", probeEpisode2, "")
	choice := func(method string, id int64, body any) *http.Response {
		t.Helper()
		return e.do(e.h, method, "/api/v1/items/"+itoa(id)+"/track-choice", body, withBearer(sesTok)).Result()
	}

	// No choice: the profile's defaults (original audio, subtitles off).
	if got := e.tracks(sesTok, ep2); !sameTracks(got, 1, nil, "profile") {
		t.Fatalf("before = %+v", got)
	}
	// Series and season have no playable file: no tracks.
	if got := e.tracks(sesTok, series); got != nil {
		t.Fatalf("series tracks = %+v", got)
	}
	if got := e.tracks(sesTok, season); got != nil {
		t.Fatalf("season tracks = %+v", got)
	}

	// A choice on episode 1 resolves by language on episode 2.
	if r := choice("PUT", ep1, map[string]any{"audioLanguage": "en", "subtitleLanguage": "en"}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT = %d", r.StatusCode)
	}
	if got := e.tracks(sesTok, ep2); !sameTracks(got, 2, intp(4), "title") {
		t.Fatalf("episode 2 = %+v", got)
	}
	// Episode 1 has no English audio: its default track; English subtitles (image) at 3.
	if got := e.tracks(sesTok, ep1); !sameTracks(got, 1, intp(3), "title") {
		t.Fatalf("episode 1 = %+v", got)
	}
	// Subtitles off by choice.
	if r := choice("PUT", series, map[string]any{"audioLanguage": "en", "subtitleLanguage": ""}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT on series = %d", r.StatusCode)
	}
	if got := e.tracks(sesTok, ep2); !sameTracks(got, 2, nil, "title") {
		t.Fatalf("subtitles off = %+v", got)
	}

	// DELETE: back to the profile.
	if r := choice("DELETE", ep2, nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE = %d", r.StatusCode)
	}
	if got := e.tracks(sesTok, ep2); !sameTracks(got, 1, nil, "profile") {
		t.Fatalf("after DELETE = %+v", got)
	}

	// 3-letter and upper-case codes are stored as ISO 639-1.
	if r := choice("PUT", series, map[string]any{"audioLanguage": "dut", "subtitleLanguage": "NLD"}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT dut/NLD = %d", r.StatusCode)
	}
	var stored [2]string
	if err := e.db.QueryRow(`SELECT audio_language, subtitle_language FROM track_choices LIMIT 1`).Scan(&stored[0], &stored[1]); err != nil || stored != [2]string{"nl", "nl"} {
		t.Fatalf("stored = %v, %v", stored, err)
	}
	if got := e.tracks(sesTok, ep2); !sameTracks(got, 1, intp(3), "title") {
		t.Fatalf("dut/NLD on episode 2 = %+v", got)
	}

	// Nynorsk (nno) is a known language too.
	if r := choice("PUT", series, map[string]any{"audioLanguage": "nno", "subtitleLanguage": ""}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT nno = %d", r.StatusCode)
	}
	if err := e.db.QueryRow(`SELECT audio_language FROM track_choices LIMIT 1`).Scan(&stored[0]); err != nil || stored[0] != "nn" {
		t.Fatalf("stored nno = %q, %v", stored[0], err)
	}

	// Invalid languages.
	w := e.do(e.h, "PUT", "/api/v1/items/"+itoa(ep1)+"/track-choice", map[string]any{"audioLanguage": "xx", "subtitleLanguage": ""}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_audio_language")
	w = e.do(e.h, "PUT", "/api/v1/items/"+itoa(ep1)+"/track-choice", map[string]any{"audioLanguage": "", "subtitleLanguage": "xyz"}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_subtitle_language")

	// Unknown item, and an item the profile may not see.
	w = e.do(e.h, "PUT", "/api/v1/items/99999/track-choice", map[string]any{"audioLanguage": "en"}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	e.hideLibrary(e.lib)
	w = e.do(e.h, "PUT", "/api/v1/items/"+itoa(ep1)+"/track-choice", map[string]any{"audioLanguage": "en"}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	w = e.do(e.h, "DELETE", "/api/v1/items/"+itoa(ep1)+"/track-choice", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")

	// Without a session: 401.
	if w := e.do(e.h, "PUT", "/api/v1/items/"+itoa(ep1)+"/track-choice", map[string]any{}); w.Code != http.StatusUnauthorized {
		t.Fatalf("without session = %d", w.Code)
	}
}

func TestTrackChoiceAboveAgeLimit(t *testing.T) {
	e := newEnv(t)
	_, sesTok, profID := e.tvSession()
	item, _ := e.movie("Sixteen", probeH264, "")
	e.rate(item, 16)
	e.limit(profID, 12)
	w := e.do(e.h, "PUT", "/api/v1/items/"+itoa(item)+"/track-choice", map[string]any{"audioLanguage": "en", "subtitleLanguage": ""}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	w = e.do(e.h, "DELETE", "/api/v1/items/"+itoa(item)+"/track-choice", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM track_choices`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("track_choices = %d, %v", n, err)
	}
}
