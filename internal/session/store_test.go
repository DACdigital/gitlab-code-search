package session

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testSecret(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func openStore(t *testing.T, path string, secret []byte) *Store {
	t.Helper()
	s, err := Open(path, secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestStoreRoundTripAndEncryption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	s := openStore(t, path, testSecret(1))
	sess := &Session{
		User:         User{ID: 7, Username: "alice"},
		AccessToken:  "access-token-plaintext-marker",
		RefreshToken: "refresh-token-plaintext-marker",
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	id, err := s.Create(sess)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(id)
	if err != nil || got.AccessToken != sess.AccessToken || got.User.Username != "alice" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := s.Get(id + "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(other id) err = %v, want ErrNotFound", err)
	}
	s.Close()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"plaintext-marker", "alice", id} {
		if bytes.Contains(raw, []byte(needle)) {
			t.Errorf("database file contains %q in clear text", needle)
		}
	}

	// A different SESSION_SECRET cannot read (and drops) the record.
	s2 := openStore(t, path, testSecret(2))
	if _, err := s2.Get(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get with wrong secret err = %v, want ErrNotFound", err)
	}
}

func TestStoreExpiryAndSweep(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "s.db"), testSecret(1))
	now := time.Now()
	s.now = func() time.Time { return now }
	live, _ := s.Create(&Session{ExpiresAt: now.Add(time.Minute)})
	dead, _ := s.Create(&Session{ExpiresAt: now.Add(-time.Second)})
	dead2, _ := s.Create(&Session{ExpiresAt: now})
	if _, err := s.Get(dead); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session returned, err = %v", err)
	}
	n, err := s.Sweep()
	if err != nil || n != 1 { // dead was already removed by Get, dead2 is swept
		t.Fatalf("Sweep = %d, %v; want 1", n, err)
	}
	if _, err := s.Get(dead2); !errors.Is(err, ErrNotFound) {
		t.Fatal("swept session still present")
	}
	if _, err := s.Get(live); err != nil {
		t.Fatalf("live session lost: %v", err)
	}
	if err := s.Delete(live); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(live); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted session still present")
	}
}

func TestSealerBindsAAD(t *testing.T) {
	a, _ := NewSealer(testSecret(1), "a")
	b, _ := NewSealer(testSecret(1), "b")
	sealed := a.Seal([]byte("hello"), []byte("ctx"))
	if got, err := a.Open(sealed, []byte("ctx")); err != nil || string(got) != "hello" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if _, err := a.Open(sealed, []byte("other")); err == nil {
		t.Error("opened with wrong aad")
	}
	if _, err := b.Open(sealed, []byte("ctx")); err == nil {
		t.Error("opened with key for another purpose")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := a.Open(sealed, []byte("ctx")); err == nil {
		t.Error("opened tampered value")
	}
	if _, err := a.Open([]byte("short"), nil); err == nil {
		t.Error("opened truncated value")
	}
}

func TestDecodeSecret(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(testSecret(9))
	if b, err := DecodeSecret(good); err != nil || len(b) != 32 {
		t.Fatalf("DecodeSecret(good) = %d bytes, %v", len(b), err)
	}
	if _, err := DecodeSecret(base64.StdEncoding.EncodeToString(make([]byte, 16))); err == nil {
		t.Error("accepted a 16-byte secret")
	}
	if _, err := DecodeSecret("not base64 !!"); err == nil {
		t.Error("accepted non-base64 secret")
	}
}
