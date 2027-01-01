package accounts

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/argon2"
)

const (
	// Version 1 uses the OWASP Argon2id minimum profile: 19 MiB, t=2, p=1.
	// Preserving this version's parameters maintains verification on upgrades.
	passwordVersion = 1
	passwordMemory  = 19 * 1024 // KiB
	passwordTime    = 2
	passwordThreads = 1
	minPassword     = 15   // Unicode code points
	maxPassword     = 1024 // bytes, before any KDF work
)

type passwordHash struct {
	Version int      `json:"version"`
	Salt    [16]byte `json:"salt"`
	Key     [32]byte `json:"key"`
}

func hashPassword(password string) passwordHash {
	hash := passwordHash{Version: passwordVersion}
	rand.Read(hash.Salt[:])
	copy(hash.Key[:], derivePassword(password, hash))
	return hash
}

func derivePassword(password string, hash passwordHash) []byte {
	return argon2.IDKey([]byte(password), hash.Salt[:], passwordTime, passwordMemory, passwordThreads, uint32(len(hash.Key)))
}

func usernameKey(username string) (string, bool) {
	if len(username) < 3 || len(username) > 32 {
		return "", false
	}
	for i := range len(username) {
		c := username[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			continue
		}
		if i == 0 || (c != '.' && c != '_' && c != '-') {
			return "", false
		}
	}
	return strings.ToLower(username), true
}

func validateNewCredentials(username, password string) (string, error) {
	key, ok := usernameKey(username)
	if !ok {
		return "", fmt.Errorf("%w: username must be 3–32 ASCII letters, digits, dots, underscores or hyphens and start with a letter or digit", ErrInvalidInput)
	}
	if len(password) > maxPassword || !utf8.ValidString(password) || utf8.RuneCountInString(password) < minPassword {
		return "", fmt.Errorf("%w: password must be valid UTF-8 with at least %d characters and at most %d bytes", ErrInvalidInput, minPassword, maxPassword)
	}
	return key, nil
}

// ResetAdminPassword changes an existing administrator's password and revokes
// their sessions in the same transaction. Only trusted local commands may call it.
func (s *Store) ResetAdminPassword(username, password string) error {
	key, err := validateNewCredentials(username, password)
	if err != nil {
		return err
	}
	hash := hashPassword(password)
	return s.db.Update(func(tx *bolt.Tx) error {
		id := tx.Bucket(usernamesBucket).Get([]byte(key))
		if id == nil {
			return ErrForbidden
		}
		user, err := loadUser(tx, id)
		if err != nil {
			return err
		}
		if !user.Admin {
			return ErrForbidden
		}
		user.Password = hash
		data, err := json.Marshal(user)
		if err != nil {
			return err
		}
		if err := tx.Bucket(usersBucket).Put(id, data); err != nil {
			return err
		}
		sessions := tx.Bucket(sessionsBucket)
		var revoke [][]byte
		if err := sessions.ForEach(func(key, value []byte) error {
			var session sessionRecord
			if err := json.Unmarshal(value, &session); err != nil {
				return fmt.Errorf("decode account session: %w", err)
			}
			if session.UserID == user.ID {
				revoke = append(revoke, append([]byte(nil), key...))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, key := range revoke {
			if err := sessions.Delete(key); err != nil {
				return err
			}
		}
		return nil
	})
}

// Authenticate verifies the supplied password and returns only the public user
// record. Callers should bound the rate and concurrency of password operations.
func (s *Store) Authenticate(username, password string) (User, error) {
	if len(password) > maxPassword || !utf8.ValidString(password) {
		return User{}, ErrInvalidCredentials
	}
	var user userRecord
	if key, ok := usernameKey(username); ok {
		if err := s.db.View(func(tx *bolt.Tx) error {
			id := tx.Bucket(usernamesBucket).Get([]byte(key))
			if id == nil {
				return nil
			}
			var err error
			user, err = loadUser(tx, id)
			return err
		}); err != nil {
			return User{}, err
		}
	}
	hash := s.dummy
	if user.ID != "" {
		hash = user.Password
	}
	// Always derive the key and compare it before checking if the user exists.
	if subtle.ConstantTimeCompare(derivePassword(password, hash), hash.Key[:]) != 1 || user.ID == "" {
		return User{}, ErrInvalidCredentials
	}
	return user.User, nil
}
