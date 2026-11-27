package accounts

import (
	"testing"
	"time"
)

func TestSessionExpiredApp(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	created := now.Add(-200 * 24 * time.Hour)
	if SessionExpired(true, false, created, now.Add(-89*24*time.Hour), now) {
		t.Fatal("app session used 89 days ago: want alive")
	}
	if !SessionExpired(true, false, created, now.Add(-91*24*time.Hour), now) {
		t.Fatal("app session used 91 days ago: want expired")
	}
	if !SessionExpired(false, true, now.Add(-31*24*time.Hour), now, now) {
		t.Fatal("web stay-signed-in session 31 days old: want expired (unchanged rule)")
	}
}
