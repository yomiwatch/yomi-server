package audioseg

import (
	"math/rand"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/segments"
)

// withIntro gives one episode of 1500 s per start, numbered from first, with
// the same 90 s intro pasted at each start (none when a start is negative).
func withIntro(r *rand.Rand, first int64, starts ...float64) []Episode {
	intro := noise(r, at(90))
	var out []Episode
	for i, s := range starts {
		ep := episode(r, first+int64(i), 1500)
		if s >= 0 {
			paste(r, ep.Print, at(s), intro, 3)
		}
		out = append(out, ep)
	}
	return out
}

// copyClip copies lenS seconds of src from srcS into dst at dstS.
func copyClip(r *rand.Rand, dst Episode, dstS float64, src Episode, srcS, lenS float64) {
	paste(r, dst.Print, at(dstS), src.Print[at(srcS):at(srcS+lenS)], 3)
}

// previously gives E2 clips of 20, 15 and 10 s from E1's body, from second s.
func previously(r *rand.Rand, e2 Episode, s float64, e1 Episode) {
	copyClip(r, e2, s, e1, 600, 20)
	copyClip(r, e2, s+20, e1, 800, 15)
	copyClip(r, e2, s+35, e1, 1000, 10)
}

func recapOfFile(t *testing.T, got map[int64][]segments.Segment, id int64) *segments.Segment {
	t.Helper()
	return find(got[id], segments.KindRecap)
}

func wantRecap(t *testing.T, rc *segments.Segment, startS, endS float64, certain bool) {
	t.Helper()
	if rc == nil {
		t.Fatalf("no recap, want %v-%v", startS, endS)
	}
	if !within(rc.StartS, startS, 0.5) || rc.EndS == nil || !within(*rc.EndS, endS, 1) {
		t.Fatalf("recap %+v end %v, want %v-%v", rc, rc.EndS, startS, endS)
	}
	if rc.Certain != certain || rc.Source != segments.SourceAudio {
		t.Fatalf("recap %+v, want certain %v from audio", rc, certain)
	}
}

func TestRecapFromPreviousEpisode(t *testing.T) {
	r := rand.New(rand.NewSource(40))
	eps := withIntro(r, 1, 60, 45, 60)
	previously(r, eps[1], 0, eps[0])
	got := Analyse(eps, nil)
	wantRecap(t, recapOfFile(t, got, 2), 0, 45, true)
	for _, id := range []int64{1, 3} {
		if rc := recapOfFile(t, got, id); rc != nil {
			t.Fatalf("episode %d: recap %+v, want none", id, rc)
		}
	}
}

func TestRecapVoiceOverStart(t *testing.T) {
	r := rand.New(rand.NewSource(41))
	eps := withIntro(r, 1, 60, 51, 60)
	previously(r, eps[1], 6, eps[0])
	wantRecap(t, recapOfFile(t, Analyse(eps, nil), 2), 0, 51, true)
}

func TestRecapEpisodeOneUsesBefore(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	before := episode(r, 100, 1500)
	eps := withIntro(r, 1, 45, 60, 60)
	previously(r, eps[0], 0, before)
	wantRecap(t, recapOfFile(t, Analyse(eps, &before), 1), 0, 45, true)
}

func TestRecapThemeIsNoRecap(t *testing.T) {
	r := rand.New(rand.NewSource(43))
	eps := withIntro(r, 1, -1, -1, -1) // before, E1, E2
	theme := noise(r, at(60))
	for _, ep := range eps {
		paste(r, ep.Print, 0, theme, 3)
	}
	if rc := recapOfFile(t, Analyse(eps[1:], &eps[0]), 3); rc != nil && rc.Certain {
		t.Fatalf("recap %+v from a theme, want none or unsure", rc)
	}
}

// With a stored intro the recap could be certain: only dropping a clip that
// sits at the same position in both earlier episodes keeps the theme out.
func TestRecapRepeatedAtSamePositionDropped(t *testing.T) {
	r := rand.New(rand.NewSource(44))
	eps := withIntro(r, 1, 400, 400, 400) // before, E1, E2
	theme := noise(r, at(200))            // too long for an intro
	for i := range eps {
		paste(r, eps[i].Print, 0, theme, 3)
		eps[i].Intro = &Span{400, 490}
	}
	got := Analyse(eps[1:], &eps[0])
	if rc := recapOfFile(t, got, 3); rc != nil {
		t.Fatalf("recap %+v from a theme at the same position, want none", rc)
	}
}

func TestRecapClipInEarlierIntroDropped(t *testing.T) {
	r := rand.New(rand.NewSource(45))
	eps := withIntro(r, 1, 60, 60, 60)
	copyClip(r, eps[1], 0, eps[0], 300, 30)
	eps[0].Skip = []Span{{300, 330}}
	if rc := recapOfFile(t, Analyse(eps, nil), 2); rc != nil {
		t.Fatalf("recap %+v from E1's intro, want none", rc)
	}
}

func TestRecapNeedsIntroForCertain(t *testing.T) {
	r := rand.New(rand.NewSource(46))
	eps := withIntro(r, 1, -1, -1)
	previously(r, eps[1], 0, eps[0])
	got := Analyse(eps, nil)
	if in := find(got[2], segments.KindIntro); in != nil {
		t.Fatalf("intro %+v, the test needs none", in)
	}
	wantRecap(t, recapOfFile(t, got, 2), 0, 45, false)
}

func TestRecapLowCoverageUnsure(t *testing.T) {
	r := rand.New(rand.NewSource(47))
	eps := withIntro(r, 1, 60, 60, 60)
	// 18 s of 54, gaps of 18 s: one cluster.
	copyClip(r, eps[1], 0, eps[0], 600, 6)
	copyClip(r, eps[1], 24, eps[0], 800, 6)
	copyClip(r, eps[1], 48, eps[0], 1000, 6)
	wantRecap(t, recapOfFile(t, Analyse(eps, nil), 2), 0, 54, false)
}

func TestRecapShortClipIgnored(t *testing.T) {
	r := rand.New(rand.NewSource(48))
	eps := withIntro(r, 1, 60, 60, 60)
	copyClip(r, eps[1], 20, eps[0], 600, 2)
	if rc := recapOfFile(t, Analyse(eps, nil), 2); rc != nil {
		t.Fatalf("recap %+v from a 2 s clip, want none", rc)
	}
}

func TestRecapSilenceIsNoRecap(t *testing.T) {
	r := rand.New(rand.NewSource(49))
	eps := withIntro(r, 1, 60, 60, 60)
	quiet := silence(r, at(30))
	copy(eps[0].Print[at(600):], quiet)
	copy(eps[1].Print, quiet)
	if rc := recapOfFile(t, Analyse(eps, nil), 2); rc != nil {
		t.Fatalf("recap %+v from silence, want none", rc)
	}
}

// With one partner only, a theme at the same position in both episodes is
// still no recap.
func TestRecapThemeOnePartnerDropped(t *testing.T) {
	r := rand.New(rand.NewSource(50))
	eps := withIntro(r, 1, -1, -1) // E1, E2; no before
	theme := noise(r, at(200))     // too long for an intro
	for i := range eps {
		paste(r, eps[i].Print, 0, theme, 3)
	}
	eps[1].Intro = &Span{400, 490}
	got := Analyse(eps, nil)
	for _, id := range []int64{1, 2} {
		if rc := recapOfFile(t, got, id); rc != nil {
			t.Fatalf("episode %d: recap %+v from a theme, want none", id, rc)
		}
	}
}

// A clip that lies half in E1's recap and half in its intro is dropped,
// though neither holds half of it alone.
func TestRecapClipAcrossEarlierRecapAndIntro(t *testing.T) {
	r := rand.New(rand.NewSource(51))
	eps := withIntro(r, 1, 60, 60, 60)
	copyClip(r, eps[1], 0, eps[0], 280, 30)
	eps[0].Skip = []Span{{290, 300}, {302, 330}}
	if rc := recapOfFile(t, Analyse(eps, nil), 2); rc != nil {
		t.Fatalf("recap %+v from E1's recap and intro, want none", rc)
	}
}

// Overlapping spans of E1 count once: 8 s of a 30 s clip is not half.
func TestRecapEarlierSpansCountOnce(t *testing.T) {
	r := rand.New(rand.NewSource(54))
	eps := withIntro(r, 1, 60, 60, 60)
	copyClip(r, eps[1], 0, eps[0], 280, 30)
	eps[0].Skip = []Span{{283, 291}, {283, 291}}
	wantRecap(t, recapOfFile(t, Analyse(eps, nil), 2), 0, 30, true)
}

// A stored intro bounds the recap before an unsure audio intro does.
func TestRecapStoredIntroBeforeUnsure(t *testing.T) {
	r := rand.New(rand.NewSource(55))
	eps := withIntro(r, 1, 250, 200) // unsure audio intro, E2 at 200 s
	previously(r, eps[1], 0, eps[0])
	copyClip(r, eps[1], 100, eps[0], 1200, 20)
	eps[1].Intro = &Span{45, 135}
	got := Analyse(eps, nil)
	if in := find(got[2], segments.KindIntro); in == nil || in.Certain || !within(in.StartS, 200, 1) {
		t.Fatalf("intro %+v, the test needs an unsure one at 200 s", in)
	}
	wantRecap(t, recapOfFile(t, got, 2), 0, 45, true)
}

func TestRecapStoredIntroCertain(t *testing.T) {
	r := rand.New(rand.NewSource(52))
	eps := withIntro(r, 1, -1, -1)
	previously(r, eps[1], 0, eps[0])
	eps[1].Intro = &Span{60, 150}
	got := Analyse(eps, nil)
	if in := find(got[2], segments.KindIntro); in != nil {
		t.Fatalf("audio intro %+v, the test needs none", in)
	}
	wantRecap(t, recapOfFile(t, got, 2), 0, 45, true)
}

// An unsure audio intro bounds the recap but does not make it certain.
func TestRecapUnsureIntroNotKnown(t *testing.T) {
	r := rand.New(rand.NewSource(53))
	eps := withIntro(r, 1, 60, 45)
	previously(r, eps[1], 0, eps[0])
	got := Analyse(eps, nil)
	if in := find(got[2], segments.KindIntro); in == nil || in.Certain {
		t.Fatalf("intro %+v, the test needs an unsure one", in)
	}
	wantRecap(t, recapOfFile(t, got, 2), 0, 45, false)
}

func BenchmarkRecapClips(b *testing.B) {
	r := rand.New(rand.NewSource(5))
	stretch, whole := noise(r, at(windowMaxS)), noise(r, at(45*60))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runs(stretch, whole, at(recapClipMinS))
	}
}

// A "next time" preview after E1's credits holds E2's cold open: the tail
// after credits that end before the file does is no recap source.
func TestRecapPreviewAfterCreditsDropped(t *testing.T) {
	r := rand.New(rand.NewSource(56))
	eps := withIntro(r, 1, 60, 60, 60)
	credits := noise(r, at(100))
	for i := range eps {
		paste(r, eps[i].Print, at(1300), credits, 3)
	}
	copyClip(r, eps[0], 1430, eps[1], 0, 40)
	got := Analyse(eps, nil)
	if cr := find(got[1], segments.KindCredits); cr == nil || cr.EndS == nil {
		t.Fatalf("E1 credits %+v, the test needs credits ending before the file", cr)
	}
	if rc := recapOfFile(t, got, 2); rc != nil && rc.Certain {
		t.Fatalf("recap %+v from E1's preview, want none or unsure", rc)
	}
}

// storedIntro gives E1, E2 and E3 without audio intro, with a stored intro
// at 360-450 s: the recap stretch is 0-360 s and the intro known.
func storedIntro(r *rand.Rand) []Episode {
	eps := withIntro(r, 1, -1, -1, -1)
	for i := range eps {
		eps[i].Intro = &Span{360, 450}
	}
	return eps
}

// Scattered short clips (reused score music) far from the recap are left
// out: the recap is the dense cluster.
func TestRecapDenseClusterOnly(t *testing.T) {
	r := rand.New(rand.NewSource(58))
	eps := storedIntro(r)
	previously(r, eps[1], 0, eps[0])
	copyClip(r, eps[1], 120, eps[0], 900, 5)
	copyClip(r, eps[1], 200, eps[0], 1100, 5)
	copyClip(r, eps[1], 280, eps[0], 1300, 5)
	wantRecap(t, recapOfFile(t, Analyse(eps, nil), 2), 0, 45, true)
}

// A cluster longer than recapMaxS is no recap at all.
func TestRecapTooLongDropped(t *testing.T) {
	r := rand.New(rand.NewSource(59))
	eps := storedIntro(r)
	for k := 0; k <= 15; k++ { // 15 s clips 5 s apart: 0-315 s
		copyClip(r, eps[1], float64(20*k), eps[0], float64(500+40*k), 15)
	}
	if rc := recapOfFile(t, Analyse(eps, nil), 2); rc != nil {
		t.Fatalf("recap %+v longer than %v s, want none", rc, recapMaxS)
	}
}

// A cluster shorter than recapMinS is no recap at all, not even unsure.
func TestRecapTooShortDropped(t *testing.T) {
	r := rand.New(rand.NewSource(60))
	eps := storedIntro(r)
	copyClip(r, eps[1], 0, eps[0], 600, 10)
	if rc := recapOfFile(t, Analyse(eps, nil), 2); rc != nil {
		t.Fatalf("recap %+v shorter than %v s, want none", rc, recapMinS)
	}
}
