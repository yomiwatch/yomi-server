package auth

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestProfileWithoutPIN(t *testing.T) {
	s, d, _ := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	tok, err := s.SelectProfile(t.Context(), dev, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 3+43 || tok[:3] != "ys_" {
		t.Fatalf("sessietoken %q", tok)
	}
	id, err := s.AuthenticateToken(t.Context(), tok)
	if err != nil || id.DeviceID != dev || id.ProfileID != p {
		t.Fatalf("identiteit %+v %v", id, err)
	}
}

func TestPINRequiredAndChecked(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	for _, bad := range []string{"123", "12345", "abcd", "12a4", "١٢٣٤"} {
		if err := s.SetPIN(ctx, p, bad); err == nil {
			t.Errorf("pincode %q geaccepteerd", bad)
		}
	}
	if err := s.SetPIN(ctx, p, "0420"); err != nil {
		t.Fatal(err)
	}
	var hash, salt []byte
	d.QueryRow(`SELECT pin_hash, pin_salt FROM profiles WHERE id=?`, p).Scan(&hash, &salt)
	if len(hash) != 32 || len(salt) != 16 || string(hash) == "0420" {
		t.Fatalf("hash %d bytes, salt %d bytes", len(hash), len(salt))
	}
	if _, err := s.SelectProfile(ctx, dev, p, ""); !errors.Is(err, ErrWrongPIN) {
		t.Fatalf("zonder pincode: %v", err)
	}
	if _, err := s.SelectProfile(ctx, dev, p, "0420"); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPIN(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectProfile(ctx, dev, p, ""); err != nil {
		t.Fatalf("na wissen pincode: %v", err)
	}
}

func TestWrongPIN6TimesBlocked(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	_, dev2 := pairDevice(t, s, "tv2")
	p := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := s.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("poging %d: %v", i+1, err)
		}
	}
	if _, err := s.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("6e foute poging: %v", err)
	}
	// Ook de juiste pincode wordt geweigerd zolang het venster loopt.
	if _, err := s.SelectProfile(ctx, dev, p, "1234"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("juiste pincode tijdens blokkade: %v", err)
	}
	// Ander apparaat heeft eigen teller.
	if _, err := s.SelectProfile(ctx, dev2, p, "1234"); err != nil {
		t.Fatalf("ander apparaat: %v", err)
	}
	c.add(time.Minute)
	if _, err := s.SelectProfile(ctx, dev, p, "1234"); err != nil {
		t.Fatalf("na een minuut: %v", err)
	}
}

func TestPINUsesConstantTimeCompare(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	s.SetPIN(ctx, p, "1234")
	orig := constantTimeEqual
	calls := 0
	constantTimeEqual = func(a, b []byte) int { calls++; return orig(a, b) }
	t.Cleanup(func() { constantTimeEqual = orig })
	s.SelectProfile(ctx, dev, p, "0000")
	s.SelectProfile(ctx, dev, p, "1234")
	if calls != 2 {
		t.Fatalf("constant-time vergelijking %d keer gebruikt, verwacht 2", calls)
	}
}

func TestSelectUnknownProfile(t *testing.T) {
	s, _, _ := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	if _, err := s.SelectProfile(t.Context(), dev, 999, ""); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("onbekend profiel: %v", err)
	}
}

func TestPINIterationsDefault(t *testing.T) {
	if defaultPINIterations != 600000 {
		t.Fatalf("standaard iteraties %d, verwacht 600000", defaultPINIterations)
	}
}

func TestConcurrentWrongPINsLimited(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	// Elke afleiding duurt even, zodat de pogingen echt overlappen.
	orig := pinIterations
	pinIterations = 200000
	t.Cleanup(func() { pinIterations = orig })
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	const n = 40
	errs := make(chan error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.SelectProfile(ctx, dev, p, "0000")
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	wrong, many := 0, 0
	for err := range errs {
		switch {
		case errors.Is(err, ErrWrongPIN):
			wrong++
		case errors.Is(err, ErrTooManyAttempts):
			many++
		default:
			t.Errorf("onverwachte fout: %v", err)
		}
	}
	if wrong > 5 || wrong+many != n {
		t.Fatalf("%d keer ErrWrongPIN, %d keer ErrTooManyAttempts; verwacht hooguit 5 gecontroleerd", wrong, many)
	}
}

func TestSetAndClearPINRevokeSessions(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	other := addProfile(t, d, "B")
	sess, _ := s.SelectProfile(ctx, dev, p, "")
	otherSess, _ := s.SelectProfile(ctx, dev, other, "")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, sess); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("sessie na SetPIN: %v", err)
	}
	if _, err := s.AuthenticateToken(ctx, otherSess); err != nil {
		t.Fatalf("sessie van ander profiel ingetrokken: %v", err)
	}
	sess, err := s.SelectProfile(ctx, dev, p, "1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPIN(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, sess); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("sessie na ClearPIN: %v", err)
	}
}
