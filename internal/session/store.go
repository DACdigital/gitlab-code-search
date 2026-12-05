package session

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

// ErrNotFound means there is no live session for the given ID.
var ErrNotFound = errors.New("session: not found")

var bucket = []byte("sessions")

// User is the GitLab identity of a signed-in user (subset of GET /api/v4/user).
type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	WebURL    string `json:"web_url"`
	IsAdmin   bool   `json:"is_admin"`
}

// Session is one signed-in browser. The GitLab tokens never leave the server.
type Session struct {
	User         User      `json:"user"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenExpiry  time.Time `json:"token_expiry"` // zero = GitLab sent no expiry
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"` // absolute end of the session (SESSION_TTL)
}

// Store keeps sessions in a bbolt file. Records are keyed by sha256(session ID), so the
// database alone does not reveal valid cookie values, and sealed with AES-GCM using the
// record key as associated data, so a record cannot be moved to another ID.
type Store struct {
	db     *bolt.DB
	sealer *Sealer
	now    func() time.Time
}

// Open opens (or creates) the store at path. secret is the decoded SESSION_SECRET.
func Open(path string, secret []byte) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open session store %s: %w", path, err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bucket)
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	sealer, err := NewSealer(secret, "gitlab-code-search session store v1")
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, sealer: sealer, now: time.Now}, nil
}

// Close closes the database file.
func (s *Store) Close() error { return s.db.Close() }

func recordKey(id string) []byte {
	k := sha256.Sum256([]byte(id))
	return k[:]
}

// Create stores sess under a new random ID and returns the ID (the cookie value).
func (s *Store) Create(sess *Session) (string, error) {
	id := RandomToken(32)
	return id, s.Put(id, sess)
}

// Put writes sess under id, replacing any previous record.
func (s *Store) Put(id string, sess *Session) error {
	plain, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	k := recordKey(id)
	sealed := s.sealer.Seal(plain, k)
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(bucket).Put(k, sealed) })
}

// Get returns the live session for id. Expired or undecryptable records are deleted and
// reported as ErrNotFound.
func (s *Store) Get(id string) (*Session, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	k := recordKey(id)
	var sealed []byte
	if err := s.db.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket(bucket).Get(k); v != nil {
			sealed = append([]byte(nil), v...)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if sealed == nil {
		return nil, ErrNotFound
	}
	sess, err := s.open(k, sealed)
	if err != nil || !s.now().Before(sess.ExpiresAt) {
		_ = s.deleteKey(k)
		return nil, ErrNotFound
	}
	return sess, nil
}

func (s *Store) open(k, sealed []byte) (*Session, error) {
	plain, err := s.sealer.Open(sealed, k)
	if err != nil {
		return nil, err
	}
	var sess Session
	if err := json.Unmarshal(plain, &sess); err != nil {
		return nil, err
	}
	return &sess, nil
}

// Delete removes the session for id. Deleting a missing session is not an error.
func (s *Store) Delete(id string) error { return s.deleteKey(recordKey(id)) }

func (s *Store) deleteKey(k []byte) error {
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(bucket).Delete(k) })
}

// Sweep deletes expired and undecryptable sessions and returns how many it removed.
func (s *Store) Sweep() (int, error) {
	now := s.now()
	removed := 0
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		var dead [][]byte
		if err := b.ForEach(func(k, v []byte) error {
			sess, err := s.open(k, v)
			if err != nil || !now.Before(sess.ExpiresAt) {
				dead = append(dead, append([]byte(nil), k...))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, k := range dead {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		removed = len(dead)
		return nil
	})
	return removed, err
}
