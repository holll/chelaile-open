// Package accounts stores local user accounts and credentials for a single server.
package accounts

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
	ErrInvalidInput       = errors.New("invalid account input")
	ErrUsernameTaken      = errors.New("username already taken")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrInvalidInvite      = errors.New("invalid or expired invite")
	ErrInvalidSession     = errors.New("invalid or expired session")
	ErrForbidden          = errors.New("account action forbidden")
	ErrAdminExists        = errors.New("admin bootstrap is unavailable after accounts exist")
)

var (
	metadataBucket  = []byte("accounts-v1-metadata")
	usersBucket     = []byte("accounts-v1-users")
	usernamesBucket = []byte("accounts-v1-usernames")
	sessionsBucket  = []byte("accounts-v1-sessions")
	invitesBucket   = []byte("accounts-v1-invites")
	pushBucket      = []byte("accounts-v1-push")
	adminKey        = []byte("bootstrap-admin")
	pushKey         = []byte("push-digest-key")
)

// User is the public account record; it never contains credentials.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
}

type userRecord struct {
	User
	Password passwordHash `json:"password"`
}

// Store is a concurrency-safe local account store. Protect the database and its
// backups against untrusted access. The store is not an HTTP rate limiter.
type Store struct {
	db         *bolt.DB
	now        func() time.Time
	dummy      passwordHash
	pushSecret [32]byte
}

// Open initializes or reopens the database at an explicit, trusted path. Its
// parent directory must exist and must not be writable by untrusted users.
// On POSIX, the database must be a regular file with mode 0600. On Windows,
// place it in a directory with a private ACL.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: database path is required", ErrInvalidInput)
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second, OpenFile: openPrivateFile})
	if err != nil {
		return nil, fmt.Errorf("open account database: %w", err)
	}
	s := &Store{db: db, now: time.Now, dummy: hashPassword(randomOpaque(32))}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{metadataBucket, usersBucket, usernamesBucket, sessionsBucket, invitesBucket, pushBucket} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		meta := tx.Bucket(metadataBucket)
		key := meta.Get(pushKey)
		if key == nil {
			// Refuse to orphan existing bindings if their digest key is missing.
			if first, _ := tx.Bucket(pushBucket).Cursor().First(); first != nil {
				return errors.New("missing push ownership digest key")
			}
			rand.Read(s.pushSecret[:])
			return meta.Put(pushKey, s.pushSecret[:])
		}
		if len(key) != len(s.pushSecret) {
			return errors.New("invalid push ownership digest key")
		}
		copy(s.pushSecret[:], key)
		return nil
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("initialize account database: %w", err), db.Close())
	}
	return s, nil
}

func openPrivateFile(path string, flag int, mode os.FileMode) (*os.File, error) {
	info, err := os.Lstat(path)
	if err == nil {
		if err := checkPrivateFile(info); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	file, err := os.OpenFile(path, flag, mode)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil {
		err = checkPrivateFile(opened)
	}
	if err == nil {
		// Lstat also ensures the path itself isn't a symlink to the open file.
		var current os.FileInfo
		current, err = os.Lstat(path)
		if err == nil && (!os.SameFile(opened, current) || (info != nil && !os.SameFile(info, opened))) {
			err = errors.New("account database path changed while opening")
		}
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func checkPrivateFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("account database must be a regular file, not a symlink")
	}
	if runtime.GOOS != "windows" && info.Mode() != 0o600 {
		return errors.New("account database must have mode 0600")
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// BootstrapAdmin creates the initial administrator only in a store with no users.
// Call it only from a trusted administrative path, never from a public endpoint.
func (s *Store) BootstrapAdmin(username, password string) (User, error) {
	key, err := validateNewCredentials(username, password)
	if err != nil {
		return User{}, err
	}
	checkEmpty := func(tx *bolt.Tx) error {
		first, _ := tx.Bucket(usersBucket).Cursor().First()
		if first != nil || tx.Bucket(metadataBucket).Get(adminKey) != nil {
			return ErrAdminExists
		}
		return nil
	}
	if err := s.db.View(checkEmpty); err != nil {
		return User{}, err
	}
	hash := hashPassword(password)
	var user User
	err = s.db.Update(func(tx *bolt.Tx) error {
		if err := checkEmpty(tx); err != nil {
			return err
		}
		var err error
		user, err = insertUser(tx, key, username, hash, true)
		if err != nil {
			return err
		}
		return tx.Bucket(metadataBucket).Put(adminKey, []byte(user.ID))
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// HasAdmin reports whether an administrator has been bootstrapped.
func (s *Store) HasAdmin() (bool, error) {
	var found bool
	err := s.db.View(func(tx *bolt.Tx) error {
		id := tx.Bucket(metadataBucket).Get(adminKey)
		if id == nil {
			return nil
		}
		admin, err := loadUser(tx, id)
		if err != nil {
			return err
		}
		if !admin.Admin {
			return errors.New("invalid bootstrap administrator reference")
		}
		found = true
		return nil
	})
	return found, err
}

func randomOpaque(size int) string {
	raw := make([]byte, size)
	rand.Read(raw) // Go 1.26 guarantees a complete read or process termination.
	return base64.RawURLEncoding.EncodeToString(raw)
}

func insertUser(tx *bolt.Tx, key, username string, hash passwordHash, admin bool) (User, error) {
	users := tx.Bucket(usersBucket)
	var id string
	for {
		id = randomOpaque(16)
		if users.Get([]byte(id)) == nil {
			break
		}
	}
	user := User{ID: id, Username: username, Admin: admin}
	data, err := json.Marshal(userRecord{User: user, Password: hash})
	if err != nil {
		return User{}, err
	}
	if err := users.Put([]byte(id), data); err != nil {
		return User{}, err
	}
	if err := tx.Bucket(usernamesBucket).Put([]byte(key), []byte(id)); err != nil {
		return User{}, err
	}
	return user, nil
}

func loadUser(tx *bolt.Tx, id []byte) (userRecord, error) {
	var user userRecord
	data := tx.Bucket(usersBucket).Get(id)
	if data == nil {
		return user, nil
	}
	if err := json.Unmarshal(data, &user); err != nil {
		return userRecord{}, fmt.Errorf("decode account record: %w", err)
	}
	if user.ID != string(id) || user.Password.Version != passwordVersion {
		return userRecord{}, errors.New("invalid or unsupported account record")
	}
	return user, nil
}
