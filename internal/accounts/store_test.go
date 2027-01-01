package accounts

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testPassword = "synthetic password: 旅行 on the bus"

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.db")
	return openAt(t, path), path
}

func openAt(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return s
}

func requireError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("error = %v; want %v", got, want)
	}
}

func bootstrap(t *testing.T, s *Store) User {
	t.Helper()
	u, err := s.BootstrapAdmin("Local-Admin", testPassword)
	if err != nil || u.ID == "" || u.Username != "Local-Admin" || !u.Admin {
		t.Fatalf("BootstrapAdmin = %+v, %v", u, err)
	}
	return u
}

func issue(t *testing.T, s *Store, admin User) (string, time.Time) {
	t.Helper()
	token, expires, err := s.IssueInvite(admin.ID)
	if _, ok := tokenDigest(token); err != nil || expires.IsZero() || !ok {
		t.Fatalf("IssueInvite returned invalid token/expiration: %v", err)
	}
	return token, expires
}

func register(t *testing.T, s *Store, invite, username string) User {
	t.Helper()
	u, err := s.Register(invite, username, testPassword)
	if err != nil || u.ID == "" || u.Username != username || u.Admin {
		t.Fatalf("Register = %+v, %v", u, err)
	}
	return u
}

func TestOpenRequiresPrivateRegularFile(t *testing.T) {
	_, err := Open("")
	requireError(t, err, ErrInvalidInput)
	_, err = Open(" \t ")
	requireError(t, err, ErrInvalidInput)

	_, path := openTestStore(t)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode() != 0o600 {
		t.Fatalf("database mode = %v; want 0600", info.Mode())
	}

	if _, err := Open(filepath.Dir(path)); err == nil {
		t.Fatal("opened a directory as an account database")
	}
	if runtime.GOOS != "windows" {
		insecure := filepath.Join(t.TempDir(), "insecure.db")
		if err := os.WriteFile(insecure, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(insecure, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(insecure); err == nil {
			t.Fatal("opened an insecure database file")
		}
		link := filepath.Join(t.TempDir(), "link.db")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(link); err == nil {
			t.Fatal("opened a symlink as an account database")
		}
	}
}

func TestBootstrapAndAuthenticate(t *testing.T) {
	s, _ := openTestStore(t)
	if found, err := s.HasAdmin(); err != nil || found {
		t.Fatalf("HasAdmin before bootstrap = %v, %v", found, err)
	}
	_, err := s.BootstrapAdmin("invalid name", testPassword)
	requireError(t, err, ErrInvalidInput)
	_, err = s.BootstrapAdmin("local-admin", "short")
	requireError(t, err, ErrInvalidInput)
	u := bootstrap(t, s)
	if found, err := s.HasAdmin(); err != nil || !found {
		t.Fatalf("HasAdmin after bootstrap = %v, %v", found, err)
	}
	_, err = s.BootstrapAdmin("second-admin", testPassword)
	requireError(t, err, ErrAdminExists)

	if got, err := s.Authenticate("LOCAL-admin", testPassword); err != nil || got != u {
		t.Fatalf("Authenticate = %+v, %v; want %+v", got, err, u)
	}
	for _, attempt := range []struct{ name, password string }{
		{u.Username, testPassword + " "},
		{"missing", testPassword},
		{" user ", testPassword},
		{u.Username, strings.Repeat("p", maxPassword+1)},
		{u.Username, "invalid \xff"},
	} {
		got, err := s.Authenticate(attempt.name, attempt.password)
		requireError(t, err, ErrInvalidCredentials)
		if got != (User{}) {
			t.Fatal("returned user on invalid credentials")
		}
	}
}

func TestInviteRetryAndAuthorization(t *testing.T) {
	s, _ := openTestStore(t)
	_, _, err := s.IssueInvite("unregistered")
	requireError(t, err, ErrForbidden)
	u := bootstrap(t, s)
	invite, _ := issue(t, s, u)
	_, err = s.Register(invite, "-invalid", testPassword)
	requireError(t, err, ErrInvalidInput)
	_, err = s.Register(invite, "custom-user", "short")
	requireError(t, err, ErrInvalidInput)
	_, err = s.Register(invite, "custom-user", strings.Repeat("界", maxPassword/3+1))
	requireError(t, err, ErrInvalidInput)
	_, err = s.Register(invite, "local-ADMIN", testPassword)
	requireError(t, err, ErrUsernameTaken)
	_, err = s.Register("malformed invite", "custom-user", testPassword)
	requireError(t, err, ErrInvalidInvite)

	ordinary := register(t, s, invite, "custom-user")
	_, err = s.Register(invite, "another-user", testPassword)
	requireError(t, err, ErrInvalidInvite)
	_, _, err = s.IssueInvite(ordinary.ID)
	requireError(t, err, ErrForbidden)
}

func TestConcurrentInviteConsumption(t *testing.T) {
	s, _ := openTestStore(t)
	invite, _ := issue(t, s, bootstrap(t, s))
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, username := range []string{"account-one", "account-two"} {
		go func() {
			<-start
			_, err := s.Register(invite, username, testPassword)
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrInvalidInvite) || b == nil && errors.Is(a, ErrInvalidInvite)) {
		t.Fatalf("concurrent use = %v, %v; want one success and one invalid invite", a, b)
	}
}

func TestConcurrentUsernameCollisionPreservesInvite(t *testing.T) {
	s, _ := openTestStore(t)
	admin := bootstrap(t, s)
	first, _ := issue(t, s, admin)
	second, _ := issue(t, s, admin)
	start := make(chan struct{})
	type result struct {
		invite string
		err    error
	}
	results := make(chan result, 2)
	for _, invite := range []string{first, second} {
		go func() {
			<-start
			_, err := s.Register(invite, "candidate", testPassword)
			results <- result{invite: invite, err: err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if b.err == nil {
		a, b = b, a
	}
	if a.err != nil || !errors.Is(b.err, ErrUsernameTaken) {
		t.Fatalf("concurrent registration = %v, %v; want one success and one taken username", a.err, b.err)
	}
	register(t, s, b.invite, "other-candidate")
}

func TestExpirationAndRevocation(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Date(2027, 1, 1, 0, 0, 0, 123, time.UTC)
	s.now = func() time.Time { return now }
	u := bootstrap(t, s)
	invite, deadline := issue(t, s, u)
	if !deadline.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("invite expires at %v", deadline)
	}
	usedBeforeDeadline, _ := issue(t, s, u)
	register(t, s, usedBeforeDeadline, "account-one")
	now = deadline
	_, err := s.Register(invite, "account-two", testPassword)
	requireError(t, err, ErrInvalidInvite)

	_, _, err = s.CreateSession("unknown")
	requireError(t, err, ErrForbidden)
	token, deadline, err := s.CreateSession(u.ID)
	if _, ok := tokenDigest(token); err != nil || !deadline.Equal(now.Add(30*24*time.Hour)) || !ok {
		t.Fatalf("CreateSession returned incorrect token/expiration: %v, %v", deadline, err)
	}
	now = deadline.Add(-time.Nanosecond)
	if got, err := s.Session(token); err != nil || got != u {
		t.Fatalf("Session before expiry = %+v, %v", got, err)
	}
	now = deadline
	_, err = s.Session(token)
	requireError(t, err, ErrInvalidSession)
	_, err = s.Session("invalid")
	requireError(t, err, ErrInvalidSession)
	revoked, _, err := s.CreateSession(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(revoked); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(revoked); err != nil {
		t.Fatal(err)
	}
	_, err = s.Session(revoked)
	requireError(t, err, ErrInvalidSession)
}

func TestExpirationRecheckedBeforeCommit(t *testing.T) {
	s, _ := openTestStore(t)
	u := bootstrap(t, s)
	invite, deadline := issue(t, s, u)
	calls := 0
	s.now = func() time.Time {
		calls++
		if calls == 1 {
			return deadline.Add(-time.Nanosecond)
		}
		return deadline
	}
	_, err := s.Register(invite, "too-late", testPassword)
	requireError(t, err, ErrInvalidInvite)
	if calls < 2 {
		t.Fatal("registration did not recheck expiry at commit")
	}
	_, err = s.Authenticate("too-late", testPassword)
	requireError(t, err, ErrInvalidCredentials)
}

func TestPersistenceAndPushOwnership(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	const pushToken = "test.external-push_credential"
	var admin, member User
	var session, pendingInvite, consumedInvite, expiredSession string
	t.Run("write", func(t *testing.T) {
		s := openAt(t, path)
		admin = bootstrap(t, s)
		consumedInvite, _ = issue(t, s, admin)
		member = register(t, s, consumedInvite, "local-member")
		pendingInvite, _ = issue(t, s, admin)
		var err error
		session, _, err = s.CreateSession(member.ID)
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return time.Now().Add(-2 * sessionTTL) }
		expiredSession, _, err = s.CreateSession(member.ID)
		if err != nil {
			t.Fatal(err)
		}
		requireError(t, s.BindPushToken("unregistered", pushToken), ErrForbidden)
		requireError(t, s.BindPushToken(member.ID, "with whitespace"), ErrInvalidInput)
		if err := s.BindPushToken(member.ID, pushToken); err != nil {
			t.Fatal(err)
		}
		if err := s.BindPushToken(member.ID, pushToken); err != nil {
			t.Fatal(err)
		}
		requireError(t, s.BindPushToken(admin.ID, pushToken), ErrForbidden)
	})
	t.Run("at rest", func(t *testing.T) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, secret := range []string{testPassword, pushToken, session, expiredSession, pendingInvite, consumedInvite} {
			if secret == "" || bytes.Contains(data, []byte(secret)) {
				t.Errorf("missing test fixture or plaintext credential %d found in database", i)
			}
		}
	})
	t.Run("reopen", func(t *testing.T) {
		s := openAt(t, path)
		if found, err := s.HasAdmin(); err != nil || !found {
			t.Fatalf("HasAdmin after reopen = %v, %v", found, err)
		}
		if got, err := s.Authenticate(admin.Username, testPassword); err != nil || got != admin {
			t.Fatalf("reopened Authenticate = %+v, %v", got, err)
		}
		if got, err := s.Session(session); err != nil || got != member {
			t.Fatalf("reopened Session = %+v, %v", got, err)
		}
		_, err := s.Session(expiredSession)
		requireError(t, err, ErrInvalidSession)
		register(t, s, pendingInvite, "new-member")
		_, err = s.Register(consumedInvite, "yet-another-member", testPassword)
		requireError(t, err, ErrInvalidInvite)
		if owns, err := s.OwnsPushToken(member.ID, pushToken); err != nil || !owns {
			t.Fatalf("reopened push ownership = %v, %v", owns, err)
		}
		if owns, err := s.OwnsPushToken(admin.ID, pushToken); err != nil || owns {
			t.Fatalf("other user's ownership = %v, %v", owns, err)
		}
		if owns, err := s.OwnsPushToken(member.ID, "unbound"); err != nil || owns {
			t.Fatalf("unbound credential ownership = %v, %v", owns, err)
		}
	})
}
