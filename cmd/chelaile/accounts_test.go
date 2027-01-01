package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holll/chelaile-open/internal/accounts"
)

func TestAdminPasswordPrompt(t *testing.T) {
	const secret = "test-only secure passphrase"
	for _, confirmation := range []string{secret, "different password"} {
		var prompts bytes.Buffer
		reads := 0
		got, err := promptAdminPassword(func() ([]byte, error) {
			reads++
			if reads == 1 {
				return []byte(secret), nil
			}
			return []byte(confirmation), nil
		}, &prompts)
		if confirmation == secret && (err != nil || string(got) != secret) {
			t.Fatal("matching passwords were not accepted")
		}
		if confirmation != secret && (err == nil || got != nil) {
			t.Fatal("nonmatching passwords were accepted")
		}
		if reads != 2 || strings.Contains(prompts.String(), secret) {
			t.Fatal("expected two prompts and no password in output")
		}
	}
}

func TestAdminPasswordCommand(t *testing.T) {
	t.Setenv("CHELAILE_AUTH_DB", filepath.Join(t.TempDir(), "accounts.db"))
	const initial = "initial synthetic password"
	const changed = "changed synthetic password"
	const memberPassword = "member synthetic password"
	run := func(name, password string, reset bool) error {
		return setAdminPassword(name, strings.NewReader(password+"\r\n"), &bytes.Buffer{}, reset)
	}
	if err := run("admin", initial, false); err != nil {
		t.Fatal(err)
	}
	if err := run("admin", changed, false); !errors.Is(err, accounts.ErrAdminExists) {
		t.Fatalf("duplicate initialization: %v", err)
	}
	store, err := openAccounts()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := store.Authenticate("admin", initial)
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.IssueInvite(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.Register(invite, "member", memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	adminToken, _, err := store.CreateSession(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	memberToken, _, err := store.CreateSession(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := run("member", changed, true); err == nil {
		t.Fatal("reset accepted a non-administrator")
	}
	if err := run("ADMIN", changed, true); err != nil {
		t.Fatal(err)
	}
	store, err = openAccounts()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Authenticate("admin", initial); !errors.Is(err, accounts.ErrInvalidCredentials) {
		t.Fatal("old password was not rejected")
	}
	if got, err := store.Authenticate("admin", changed); err != nil || got != admin {
		t.Fatal("admin cannot use the changed password with the same identity")
	}
	if _, err := store.Session(adminToken); !errors.Is(err, accounts.ErrInvalidSession) {
		t.Fatal("old admin session was not revoked")
	}
	if got, err := store.Session(memberToken); err != nil || got != member {
		t.Fatal("unrelated session was modified")
	}
}
