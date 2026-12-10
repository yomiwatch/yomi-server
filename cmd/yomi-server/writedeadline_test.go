package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWriteWithin(t *testing.T) {
	oldShort, oldLong := writeTimeout, longWriteTimeout
	writeTimeout, longWriteTimeout = 50*time.Millisecond, 5*time.Second
	t.Cleanup(func() { writeTimeout, longWriteTimeout = oldShort, oldLong })

	body := strings.Repeat("x", 1<<20)
	srv := httptest.NewServer(writeWithin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond) // past the short deadline
		io.WriteString(w, body)
	})))
	defer srv.Close()

	get := func(path string) (int, error) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return len(b), err
	}
	if n, err := get("/api/v1/home"); err == nil && n == len(body) {
		t.Fatal("a write past the deadline went through")
	}
	for _, p := range []string{"/api/v1/stream/k/s/seg1.m4s", "/admin/api/v1/hardware/test"} {
		if n, err := get(p); err != nil || n != len(body) {
			t.Fatalf("%s: %d bytes, %v", p, n, err)
		}
	}
}
