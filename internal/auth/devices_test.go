package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLocalCodeApproveExchange(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	code, exp, err := s.RequestLocalCode(ctx, "Woonkamer")
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 6 || strings.Trim(code, "ABCDEFGHJKMNPQRSTUVWXYZ23456789") != "" {
		t.Fatalf("code %q niet in Connect-alfabet", code)
	}
	if want := c.now().Add(10 * time.Minute); !exp.Equal(want) {
		t.Fatalf("verloopt %v, verwacht %v", exp, want)
	}
	// Invoer met kleine letters en spatie moet ook werken.
	in := strings.ToLower(code[:3] + " " + code[3:])
	if err := s.Approve(ctx, in); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Exchange(ctx, in, "", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "yd_") || len(tok) != 3+43 {
		t.Fatalf("token %q heeft verkeerde vorm", tok)
	}
	var name, hash string
	if err := d.QueryRow(`SELECT name, token_hash FROM devices`).Scan(&name, &hash); err != nil {
		t.Fatal(err)
	}
	if name != "Woonkamer" {
		t.Errorf("naam %q", name)
	}
	if hash == tok || len(hash) != 64 {
		t.Errorf("token niet als sha256-hex opgeslagen: %q", hash)
	}
	// Eenmalig.
	if _, err := s.Exchange(ctx, code, "x", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("tweede keer ruilen: %v", err)
	}
}

func TestUnapprovedLocalCodeFails(t *testing.T) {
	s, _, _ := newTest(t)
	ctx := t.Context()
	code, _, err := s.RequestLocalCode(ctx, "tv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, code, "tv", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("niet-goedgekeurde code: %v", err)
	}
}

func TestConnectClaimExchangesOnce(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "k7p 4qx", "tv", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("tweede keer: %v", err)
	}
}

func TestConnectClaimExpiryCappedAt10Min(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	c.add(10*time.Minute + time.Second)
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("na 10 min: %v", err)
	}
}

func TestExpiredCodeFails(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	code, _, _ := s.RequestLocalCode(ctx, "tv")
	if err := s.Approve(ctx, code); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	c.add(10*time.Minute + time.Second)
	if _, err := s.Exchange(ctx, code, "tv", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("verlopen lokaal: %v", err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("verlopen connect: %v", err)
	}
}

func TestGenericErrorUnknownVsExpired(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	code, _, _ := s.RequestLocalCode(ctx, "tv")
	s.Approve(ctx, code)
	c.add(11 * time.Minute)
	_, errExpired := s.Exchange(ctx, code, "tv", "10.0.0.1")
	_, errUnknown := s.Exchange(ctx, "ZZZZZZ", "tv", "10.0.0.1")
	_, errGarbage := s.Exchange(ctx, "!!", "tv", "10.0.0.1")
	code2, _, _ := s.RequestLocalCode(ctx, "tv")
	_, errUnapproved := s.Exchange(ctx, code2, "tv", "10.0.0.1")
	for _, e := range []error{errExpired, errUnknown, errGarbage, errUnapproved} {
		if e == nil || e.Error() != errUnknown.Error() || !errors.Is(e, ErrInvalidCode) {
			t.Fatalf("foutmeldingen verschillen: %v / %v / %v / %v", errExpired, errUnknown, errGarbage, errUnapproved)
		}
	}
}

func TestApproveOnlyLocalUnexpired(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.Approve(ctx, "ZZZZZZ"); err == nil {
		t.Error("onbekende code goedgekeurd")
	}
	s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute))
	if err := s.Approve(ctx, "K7P4QX"); err == nil {
		t.Error("connect-code via Approve goedgekeurd")
	}
	code, _, _ := s.RequestLocalCode(ctx, "tv")
	c.add(11 * time.Minute)
	if err := s.Approve(ctx, code); err == nil {
		t.Error("verlopen code goedgekeurd")
	}
}

func TestExchangeRateLimitPerIP(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	for i := 0; i < 10; i++ {
		if _, err := s.Exchange(ctx, "ZZZZZZ", "tv", "10.0.0.9"); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("poging %d: %v", i+1, err)
		}
	}
	// 11e poging: geblokkeerd, ook met een geldige code.
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.9"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("11e poging: %v", err)
	}
	// Ander IP heeft eigen teller.
	if _, err := s.Exchange(ctx, "ZZZZZZ", "tv", "10.0.0.8"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("ander IP: %v", err)
	}
	c.add(time.Minute)
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.9"); err != nil {
		t.Fatalf("na een minuut: %v", err)
	}
}

func TestRemovedDeviceTokensRejected(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	tok, devID := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	sess, err := s.SelectProfile(ctx, devID, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDevice(ctx, devID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, tok); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("apparaattoken na verwijderen: %v", err)
	}
	if _, err := s.AuthenticateToken(ctx, sess); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("sessietoken na verwijderen: %v", err)
	}
}

func TestUsedCodeStaysUsedAfterDeviceRemoved(t *testing.T) {
	s, _, _ := newTest(t)
	ctx := t.Context()
	s.RecordConnectClaim(ctx, "K7P4QX", s.now().Add(5*time.Minute))
	tok, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := s.AuthenticateToken(ctx, tok)
	if err := s.RemoveDevice(ctx, id.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("code opnieuw bruikbaar na verwijderen apparaat: %v", err)
	}
}

func TestLastSeenThrottled(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	tok, devID := pairDevice(t, s, "tv")
	seen := func() int64 {
		var v int64
		d.QueryRow(`SELECT last_seen FROM devices WHERE id=?`, devID).Scan(&v)
		return v
	}
	first := seen()
	c.add(30 * time.Second)
	s.AuthenticateToken(ctx, tok)
	if seen() != first {
		t.Fatal("last_seen binnen een minuut bijgewerkt")
	}
	c.add(31 * time.Second)
	s.AuthenticateToken(ctx, tok)
	if seen() != c.now().Unix() {
		t.Fatalf("last_seen niet bijgewerkt: %d", seen())
	}
}

func TestUsedLongExpiredCodeCanBeClaimedAgain(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	// Kort na verlopen blijft een gebruikte code bewaard (en blokkeert).
	c.add(10 * time.Minute)
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute)); err == nil {
		t.Fatal("gebruikte code direct opnieuw geclaimd")
	}
	c.add(time.Hour)
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute)); err != nil {
		t.Fatalf("lang verlopen gebruikte code blokkeert nieuwe claim: %v", err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv2", "10.0.0.1"); err != nil {
		t.Fatalf("nieuwe claim inruilen: %v", err)
	}
}
