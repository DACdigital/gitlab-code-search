package search

import (
	"crypto/sha256"
	"sync"
)

// MaxConcurrentPerToken is how many searches one GitLab token may run at the same time, in the
// API (/app/api/search) and the MCP server (search_code) each. A search holds a Zoekt query and
// its reply in memory, so one user firing many in parallel could starve everyone else.
const MaxConcurrentPerToken = 4

// Limiter bounds concurrent work per token. Tokens are held only as SHA-256 hashes. The zero
// value is not usable; call NewLimiter.
type Limiter struct {
	max int
	mu  sync.Mutex
	n   map[[32]byte]int // in-flight count per token hash; entries are deleted at zero
}

// NewLimiter returns a Limiter that allows max concurrent acquisitions per token.
func NewLimiter(max int) *Limiter {
	return &Limiter{max: max, n: map[[32]byte]int{}}
}

// Acquire takes a slot for token. It never blocks: ok is false when the token already holds max
// slots. Call release exactly once when ok is true.
func (l *Limiter) Acquire(token string) (release func(), ok bool) {
	k := sha256.Sum256([]byte("gcs-limit\x00" + token))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n[k] >= l.max {
		return nil, false
	}
	l.n[k]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.n[k]--; l.n[k] <= 0 {
				delete(l.n, k)
			}
		})
	}, true
}

// inFlight returns the number of tokens with at least one slot (tests).
func (l *Limiter) inFlight() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.n)
}
