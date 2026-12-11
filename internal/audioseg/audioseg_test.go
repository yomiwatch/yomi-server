package audioseg

import (
	"math"
	"math/rand"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/segments"
)

// episode gives an episode of durS seconds of noise.
func episode(r *rand.Rand, id int64, durS float64) Episode {
	return Episode{FileID: id, DurationS: durS, Print: noise(r, int(durS/step))}
}

// at gives the value index of second s.
func at(s float64) int { return int(math.Round(s / step)) }

// season gives one episode of durS per start, with the same block of lenS
// seconds pasted at each start (seconds), copies with 3 bits flipped.
func season(seed int64, durS, lenS float64, starts ...float64) []Episode {
	r := rand.New(rand.NewSource(seed))
	block := noise(r, at(lenS))
	var out []Episode
	for i, s := range starts {
		ep := episode(r, int64(i+1), durS)
		paste(r, ep.Print, at(s), block, 3)
		out = append(out, ep)
	}
	return out
}

func find(segs []segments.Segment, k segments.Kind) *segments.Segment {
	for i := range segs {
		if segs[i].Kind == k {
			return &segs[i]
		}
	}
	return nil
}

func within(got, want, tol float64) bool { return math.Abs(got-want) <= tol }

func TestIntroCertainInThreeEpisodes(t *testing.T) {
	starts := []float64{60, 75, 60, 120}
	eps := season(10, 1500, 90, starts...)
	got := Analyse(eps, nil)
	for i, ep := range eps {
		in := find(got[ep.FileID], segments.KindIntro)
		if in == nil {
			t.Fatalf("episode %d: no intro (%+v)", i+1, got[ep.FileID])
		}
		if !within(in.StartS, starts[i], 1) || in.EndS == nil || !within(*in.EndS-in.StartS, 90, 2) {
			t.Fatalf("episode %d: intro %+v end %v, want start %v length 90", i+1, in, in.EndS, starts[i])
		}
		if !in.Certain || in.Source != segments.SourceAudio {
			t.Fatalf("episode %d: intro %+v, want certain audio", i+1, in)
		}
	}
}

func TestIntroUnsureWithOnePartner(t *testing.T) {
	eps := season(11, 1500, 90, 60, 75)
	got := Analyse(eps, nil)
	for i, ep := range eps {
		in := find(got[ep.FileID], segments.KindIntro)
		if in == nil {
			t.Fatalf("episode %d: no intro", i+1)
		}
		if in.Certain {
			t.Fatalf("episode %d: intro certain with one partner", i+1)
		}
	}
}

func TestIntroTooShortOrLong(t *testing.T) {
	for _, lenS := range []float64{10, 200} {
		eps := season(12, 1500, lenS, 60, 60, 60, 60)
		got := Analyse(eps, nil)
		for i, ep := range eps {
			if in := find(got[ep.FileID], segments.KindIntro); in != nil {
				t.Fatalf("block of %v s, episode %d: intro %+v", lenS, i+1, in)
			}
		}
	}
}

func TestIntroOutsideWindow(t *testing.T) {
	eps := season(13, 1500, 90, 600, 600, 600, 600) // 40 %
	got := Analyse(eps, nil)
	for i, ep := range eps {
		if len(got[ep.FileID]) != 0 {
			t.Fatalf("episode %d: %+v", i+1, got[ep.FileID])
		}
	}
}

func TestCreditsCertainToEnd(t *testing.T) {
	eps := season(14, 1500, 60, 1430, 1430, 1430, 1430) // ends 10 s before the end
	got := Analyse(eps, nil)
	for i, ep := range eps {
		c := find(got[ep.FileID], segments.KindCredits)
		if c == nil {
			t.Fatalf("episode %d: no credits", i+1)
		}
		if !within(c.StartS, 1430, 1) || c.EndS != nil || !c.Certain {
			t.Fatalf("episode %d: credits %+v end %v, want certain from 1430 to the end", i+1, c, c.EndS)
		}
	}
}

func TestCreditsNotToEndUnsure(t *testing.T) {
	eps := season(15, 1500, 60, 1320, 1320, 1320, 1320) // ends 120 s before the end
	got := Analyse(eps, nil)
	for i, ep := range eps {
		c := find(got[ep.FileID], segments.KindCredits)
		if c == nil {
			t.Fatalf("episode %d: no credits", i+1)
		}
		if c.Certain || c.EndS == nil || !within(c.StartS, 1320, 1) || !within(*c.EndS, 1380, 2) {
			t.Fatalf("episode %d: credits %+v end %v, want unsure 1320-1380", i+1, c, c.EndS)
		}
	}
}

func TestUnrelatedSeasonFindsNothing(t *testing.T) {
	r := rand.New(rand.NewSource(16))
	var eps []Episode
	for i := 0; i < 5; i++ {
		eps = append(eps, episode(r, int64(i+1), 1500))
	}
	got := Analyse(eps, nil)
	for _, ep := range eps {
		if len(got[ep.FileID]) != 0 {
			t.Fatalf("episode %d: %+v", ep.FileID, got[ep.FileID])
		}
	}
}

func TestNoAudioEpisodeSkipped(t *testing.T) {
	eps := season(17, 1500, 90, 60, 60, 60, 60, 60)
	eps[2].Print = nil
	got := Analyse(eps, nil)
	if len(got[eps[2].FileID]) != 0 {
		t.Fatalf("episode without audio: %+v", got[eps[2].FileID])
	}
	for i, ep := range eps {
		if i == 2 {
			continue
		}
		in := find(got[ep.FileID], segments.KindIntro)
		if in == nil || !in.Certain {
			t.Fatalf("episode %d: intro %+v, want certain", i+1, in)
		}
	}
}

func TestPartnersBounded(t *testing.T) {
	r := rand.New(rand.NewSource(18))
	var eps []Episode
	for i := 0; i < 30; i++ {
		eps = append(eps, episode(r, int64(i+1), 400))
	}
	count := map[int64]int{}
	onCompare = func(a, b int64) { count[a]++; count[b]++ }
	defer func() { onCompare = nil }()

	Analyse(eps, nil)
	if len(count) != 30 {
		t.Fatalf("%d episodes compared, want 30", len(count))
	}
	for id, n := range count {
		if n > 4 {
			t.Fatalf("episode %d compared %d times, want at most 4", id, n)
		}
	}
}

// pair gives three episodes of 1500 s of noise: the middle one (X) shares
// block p with the first and block q with the last, each at the same
// position in both episodes.
func pair(seed int64, pAt, pLen, qAt, qLen float64) []Episode {
	r := rand.New(rand.NewSource(seed))
	eps := []Episode{episode(r, 1, 1500), episode(r, 2, 1500), episode(r, 3, 1500)}
	p, q := noise(r, at(pLen)), noise(r, at(qLen))
	paste(r, eps[0].Print, at(pAt), p, 3)
	paste(r, eps[1].Print, at(pAt), p, 3)
	paste(r, eps[1].Print, at(qAt), q, 3)
	paste(r, eps[2].Print, at(qAt), q, 3)
	return eps
}

func TestIntroPartnersDisagreeUnsure(t *testing.T) {
	eps := pair(19, 30, 60, 200, 60)
	got := Analyse(eps, nil)
	in := find(got[2], segments.KindIntro)
	if in == nil {
		t.Fatalf("X: no intro (%+v)", got[2])
	}
	if in.Certain {
		t.Fatalf("X: intro %+v certain while its two partners match different stretches", in)
	}
}

func TestCreditsToEndOnePartnerAgreesUnsure(t *testing.T) {
	eps := pair(20, 1430, 60, 1200, 30) // p runs to 10 s before the end
	got := Analyse(eps, nil)
	c := find(got[2], segments.KindCredits)
	if c == nil {
		t.Fatalf("X: no credits (%+v)", got[2])
	}
	if c.Certain || c.EndS != nil || !within(c.StartS, 1430, 1) {
		t.Fatalf("X: credits %+v end %v, want unsure from 1430 to the end", c, c.EndS)
	}
}

// silence gives n near-constant values, as chromaprint gives for silence
// or a steady hum: one value with a bit flipped now and then.
func silence(r *rand.Rand, n int) []uint32 {
	base := r.Uint32()
	out := make([]uint32, n)
	for i := range out {
		out[i] = base
		if i%20 == 0 {
			base ^= 1 << uint(r.Intn(32))
		}
	}
	return out
}

func TestSilenceGivesNothing(t *testing.T) {
	r := rand.New(rand.NewSource(21))
	quiet := silence(r, at(40))
	var eps []Episode
	for i, s := range []float64{40, 100, 160, 220} {
		ep := episode(r, int64(i+1), 1500)
		copy(ep.Print[at(s):], quiet)      // intro window
		copy(ep.Print[at(1150+s):], quiet) // credits window
		eps = append(eps, ep)
	}
	got := Analyse(eps, nil)
	for _, ep := range eps {
		if len(got[ep.FileID]) != 0 {
			t.Fatalf("episode %d: %+v from silence", ep.FileID, got[ep.FileID])
		}
	}
}

// introNextTo gives 4 episodes of 1500 s with the same 90 s intro at 30 s
// and, per episode, block other pasted at otherAt[i].
func introNextTo(seed int64, other []uint32, otherAt ...float64) []Episode {
	r := rand.New(rand.NewSource(seed))
	intro := noise(r, at(90))
	var eps []Episode
	for i, s := range otherAt {
		ep := episode(r, int64(i+1), 1500)
		paste(r, ep.Print, at(30), intro, 3)
		copy(ep.Print[at(s):], other)
		eps = append(eps, ep)
	}
	return eps
}

func wantIntroAt30(t *testing.T, eps []Episode) {
	t.Helper()
	got := Analyse(eps, nil)
	for _, ep := range eps {
		in := find(got[ep.FileID], segments.KindIntro)
		if in == nil || !in.Certain || !within(in.StartS, 30, 1) || !within(*in.EndS-in.StartS, 90, 2) {
			t.Fatalf("episode %d: intro %+v, want certain 30-120 (%+v)", ep.FileID, in, got[ep.FileID])
		}
	}
}

func TestIntroFoundNextToLongerSilence(t *testing.T) {
	r := rand.New(rand.NewSource(22))
	wantIntroAt30(t, introNextTo(23, silence(r, at(120)), 150, 170, 190, 210))
}

func TestIntroFoundNextToTooLongScene(t *testing.T) {
	r := rand.New(rand.NewSource(24))
	wantIntroAt30(t, introNextTo(25, noise(r, at(200)), 150, 150, 150, 150))
}
