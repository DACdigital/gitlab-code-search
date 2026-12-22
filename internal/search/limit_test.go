package search

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestLimiterPerToken(t *testing.T) {
	l := NewLimiter(2)
	r1, ok1 := l.Acquire("a")
	r2, ok2 := l.Acquire("a")
	if !ok1 || !ok2 {
		t.Fatal("first two slots refused")
	}
	if _, ok := l.Acquire("a"); ok {
		t.Fatal("third concurrent slot granted")
	}
	rb, ok := l.Acquire("b") // other tokens are independent
	if !ok {
		t.Fatal("other token refused")
	}
	r1()
	r1() // release is idempotent
	r3, ok := l.Acquire("a")
	if !ok {
		t.Fatal("slot not returned on release")
	}
	if _, ok := l.Acquire("a"); ok {
		t.Fatal("double release freed two slots")
	}
	r2()
	r3()
	rb()
	if n := l.inFlight(); n != 0 {
		t.Fatalf("%d tokens still tracked after release", n)
	}
	for k := range l.n {
		if string(k[:]) == "a" {
			t.Fatal("token used as map key")
		}
	}
}

func TestLimiterConcurrent(t *testing.T) {
	l := NewLimiter(MaxConcurrentPerToken)
	var mu sync.Mutex
	held, peak := 0, 0
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 200 {
				release, ok := l.Acquire("tok")
				if !ok {
					continue
				}
				mu.Lock()
				held++
				peak = max(peak, held)
				mu.Unlock()
				runtime.Gosched()
				mu.Lock()
				held--
				mu.Unlock()
				release()
			}
		}()
	}
	close(start)
	wg.Wait()
	if peak > MaxConcurrentPerToken || peak == 0 {
		t.Fatalf("peak concurrency %d, limit %d", peak, MaxConcurrentPerToken)
	}
	if l.inFlight() != 0 {
		t.Fatal("slots leaked")
	}
}

// endlessZoekt answers like zoekt-webserver with one file whose single line never ends, as a
// huge minified file would (base64 in JSON). Without a cap the reply would be read forever.
func endlessZoekt(t *testing.T) *httptest.Server {
	t.Helper()
	chunk := strings.Repeat("QUFB", 16<<10) // base64 of "AAA..."
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprint(w, `{"Result":{"Files":[{"FileName":"min.js","LineMatches":[{"Line":"`); err != nil {
			return
		}
		for r.Context().Err() == nil {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestBackendReplyCapped: a reply over MaxResponseBytes fails with ErrTooLarge after reading at
// most the cap, and memory stays bounded by it, far below the 256 MiB container limit.
func TestBackendReplyCapped(t *testing.T) {
	srv := endlessZoekt(t)
	b := &HTTPBackend{URL: srv.URL}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := b.Search(context.Background(), "x", []uint32{1}, nil)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatal("too large must not look like an outage")
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 6*MaxResponseBytes {
		t.Fatalf("allocated %d MiB for a capped reply", alloc>>20)
	}
	if after.HeapInuse > 160<<20 {
		t.Fatalf("heap in use %d MiB after a capped reply", after.HeapInuse>>20)
	}
}

// TestBackendReplyUnderCap: a large but legal reply (a long line in many files) is decoded.
func TestBackendReplyUnderCap(t *testing.T) {
	line := strings.Repeat("QUFB", 4<<10) // 16 KiB base64 per line
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var files []string
		for i := range 500 {
			files = append(files, fmt.Sprintf(`{"FileName":"f%d","RepositoryID":1,"LineMatches":[{"Line":"%s","LineNumber":1}]}`, i, line))
		}
		fmt.Fprintf(w, `{"Result":{"Files":[%s]}}`, strings.Join(files, ","))
	}))
	t.Cleanup(srv.Close)
	res, err := (&HTTPBackend{URL: srv.URL}).Search(context.Background(), "x", nil, nil)
	if err != nil || len(res.Files) != 500 {
		t.Fatalf("got %v", err)
	}
}
