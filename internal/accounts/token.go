package accounts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	tokenSize  = 32
	sessionTTL = 30 * 24 * time.Hour
	inviteTTL  = 24 * time.Hour
)

type sessionRecord struct {
	UserID    string    `json:"userId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func tokenDigest(token string) ([sha256.Size]byte, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(tokenSize) {
		return [sha256.Size]byte{}, false
	}
	var raw [tokenSize]byte
	if n, err := base64.RawURLEncoding.Strict().Decode(raw[:], []byte(token)); err != nil || n != tokenSize {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(token)), true
}

func newToken(bucket *bolt.Bucket) (string, [sha256.Size]byte) {
	for {
		token := randomOpaque(tokenSize)
		digest := sha256.Sum256([]byte(token))
		if bucket.Get(digest[:]) == nil {
			return token, digest
		}
	}
}

// CreateSession issues a 30-day non-sliding session for an existing user.
func (s *Store) CreateSession(userID string) (string, time.Time, error) {
	var token string
	var expiresAt time.Time
	err := s.db.Update(func(tx *bolt.Tx) error {
		user, err := loadUser(tx, []byte(userID))
		if err != nil {
			return err
		}
		if user.ID == "" {
			return ErrForbidden
		}
		bucket := tx.Bucket(sessionsBucket)
		issued, digest := newToken(bucket)
		token = issued
		expiresAt = s.now().UTC().Add(sessionTTL)
		data, err := json.Marshal(sessionRecord{UserID: user.ID, ExpiresAt: expiresAt})
		if err != nil {
			return err
		}
		return bucket.Put(digest[:], data)
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

// Session resolves an unexpired session to an existing user.
func (s *Store) Session(token string) (User, error) {
	digest, ok := tokenDigest(token)
	if !ok {
		return User{}, ErrInvalidSession
	}
	var user userRecord
	err := s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket(sessionsBucket).Get(digest[:])
		if data == nil {
			return ErrInvalidSession
		}
		var session sessionRecord
		if err := json.Unmarshal(data, &session); err != nil {
			return fmt.Errorf("decode account session: %w", err)
		}
		if !s.now().Before(session.ExpiresAt) {
			return ErrInvalidSession
		}
		var err error
		user, err = loadUser(tx, []byte(session.UserID))
		if err != nil {
			return err
		}
		if user.ID == "" {
			return ErrInvalidSession
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return user.User, nil
}

// DeleteSession revokes a session. A well-formed token that does not exist is a no-op.
func (s *Store) DeleteSession(token string) error {
	digest, ok := tokenDigest(token)
	if !ok {
		return ErrInvalidSession
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(sessionsBucket).Delete(digest[:])
	})
}

// IssueInvite issues a single-use 24-hour invite if adminID refers to an
// administrator in this store.
func (s *Store) IssueInvite(adminID string) (string, time.Time, error) {
	var token string
	var expiresAt time.Time
	err := s.db.Update(func(tx *bolt.Tx) error {
		admin, err := loadUser(tx, []byte(adminID))
		if err != nil {
			return err
		}
		if !admin.Admin {
			return ErrForbidden
		}
		bucket := tx.Bucket(invitesBucket)
		issued, digest := newToken(bucket)
		token = issued
		expiresAt = s.now().UTC().Add(inviteTTL)
		data, err := expiresAt.MarshalBinary()
		if err != nil {
			return err
		}
		return bucket.Put(digest[:], data)
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

// Register creates a regular user and consumes the invite in one transaction.
// Failed validation or a duplicate username leaves the invite usable.
func (s *Store) Register(inviteToken, username, password string) (User, error) {
	key, err := validateNewCredentials(username, password)
	if err != nil {
		return User{}, err
	}
	digest, ok := tokenDigest(inviteToken)
	if !ok {
		return User{}, ErrInvalidInvite
	}
	check := func(tx *bolt.Tx) error {
		data := tx.Bucket(invitesBucket).Get(digest[:])
		if data == nil {
			return ErrInvalidInvite
		}
		var expiresAt time.Time
		if err := expiresAt.UnmarshalBinary(data); err != nil {
			return fmt.Errorf("decode account invite: %w", err)
		}
		if !s.now().Before(expiresAt) {
			return ErrInvalidInvite
		}
		if tx.Bucket(usernamesBucket).Get([]byte(key)) != nil {
			return ErrUsernameTaken
		}
		return nil
	}
	// Cheap preflight avoids the KDF for invalid invites and obvious duplicates.
	// Repeat the check with the writer lock after the KDF to prevent races.
	if err := s.db.View(check); err != nil {
		return User{}, err
	}
	hash := hashPassword(password)
	var user User
	err = s.db.Update(func(tx *bolt.Tx) error {
		if err := check(tx); err != nil {
			return err
		}
		var err error
		user, err = insertUser(tx, key, username, hash, false)
		if err != nil {
			return err
		}
		return tx.Bucket(invitesBucket).Delete(digest[:])
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *Store) pushDigest(token string) ([]byte, error) {
	if len(token) == 0 || len(token) > 4096 {
		return nil, fmt.Errorf("%w: invalid push credential length", ErrInvalidInput)
	}
	for i := range len(token) {
		if token[i] < '!' || token[i] > '~' {
			return nil, fmt.Errorf("%w: push credential must be printable ASCII without spaces", ErrInvalidInput)
		}
	}
	// Externally supplied credentials may not be random. Key their digest to
	// this store rather than using the unkeyed hash used for our random tokens.
	digest := hmac.New(sha256.New, s.pushSecret[:])
	digest.Write([]byte(token))
	return digest.Sum(nil), nil
}

// BindPushToken assigns an external credential to an existing user. Repeating
// a binding for the same user is harmless; no other user can take it over.
func (s *Store) BindPushToken(userID, token string) error {
	digest, err := s.pushDigest(token)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		user, err := loadUser(tx, []byte(userID))
		if err != nil {
			return err
		}
		if user.ID == "" {
			return ErrForbidden
		}
		bucket := tx.Bucket(pushBucket)
		owner := bucket.Get(digest)
		if owner == nil {
			return bucket.Put(digest, []byte(user.ID))
		}
		if string(owner) != user.ID {
			return ErrForbidden
		}
		return nil
	})
}

// OwnsPushToken reports whether the credential is bound to the given user.
func (s *Store) OwnsPushToken(userID, token string) (bool, error) {
	digest, err := s.pushDigest(token)
	if err != nil {
		return false, err
	}
	var owns bool
	err = s.db.View(func(tx *bolt.Tx) error {
		owner := tx.Bucket(pushBucket).Get(digest)
		owns = owner != nil && string(owner) == userID
		return nil
	})
	return owns, err
}
