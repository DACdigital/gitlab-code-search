package httpx

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestWriteDeadline: a response still being written after the deadline is cut off, so a client
// that stops reading cannot hold the connection; a fast response is unaffected.
func TestWriteDeadline(t *testing.T) {
	big := strings.Repeat("x", 64<<10)
	srv := httptest.NewServer(WriteDeadline(200*time.Millisecond, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fast" {
			_, _ = io.WriteString(w, "ok")
			return
		}
		for range 10000 { // ~640 MiB: far more than socket buffers hold
			if _, err := io.WriteString(w, big); err != nil {
				return
			}
		}
	})))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/fast")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "ok" {
		t.Fatalf("fast: %q", b)
	}

	// A client that reads the headers and then nothing.
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /slow HTTP/1.1\r\nHost: x\r\n\r\n")
	if _, err := bufio.NewReader(conn).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // past the deadline, without reading
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := io.Copy(io.Discard, conn)
	if err == nil && n >= int64(len(big))*10000 {
		t.Fatal("whole response written despite the deadline")
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("connection kept open after the write deadline")
	}
}
