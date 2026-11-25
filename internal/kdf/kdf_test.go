package kdf

import (
	"bytes"
	"crypto/pbkdf2"
	"crypto/sha256"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyMatchesPBKDF2(t *testing.T) {
	got, err := Key("secret", []byte("salt-salt"), 1000, 32)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := pbkdf2.Key(sha256.New, "secret", []byte("salt-salt"), 1000, 32)
	if !bytes.Equal(got, want) {
		t.Fatal("Key differs from pbkdf2.Key")
	}
}

func TestKeyIsBounded(t *testing.T) {
	if want := max(1, runtime.NumCPU()/2); Slots() != want {
		t.Fatalf("Slots() = %d, want %d", Slots(), want)
	}
	// Fill every slot by hand: a derivation must wait for one.
	for range Slots() {
		slots <- struct{}{}
	}
	var done atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		Key("x", []byte("y"), 1, 8)
		done.Store(true)
	}()
	time.Sleep(50 * time.Millisecond)
	if done.Load() {
		t.Fatal("a derivation ran while every slot was taken")
	}
	<-slots
	wg.Wait()
	for range Slots() - 1 {
		<-slots
	}
}
