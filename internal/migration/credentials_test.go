package migration

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// A stdin-only store writes a short secret through "security -i" and refuses
// a long one instead of passing it in argv.
func TestKeychainStore_StdinOnlyRefusesArgv(t *testing.T) {
	var calls [][]string
	var stdins []string
	k := &KeychainStore{stdinOnly: true, run: func(stdin, _ string, args ...string) (string, string, int, error) {
		calls = append(calls, args)
		stdins = append(stdins, stdin)
		return "", "", 0, nil
	}}
	short := []byte("sk-ant-oat01-" + strings.Repeat("x", 100))
	if err := k.Set("ccp-account-token-c1", "ccp", short); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []string{"-i"}) || !strings.Contains(stdins[0], "-X ") {
		t.Fatalf("short write: %v", calls)
	}
	long := []byte(strings.Repeat("y", 3000))
	err := k.Set("ccp-account-token-c1", "ccp", long)
	if err == nil || !strings.Contains(err.Error(), "refusing to pass it in argv") {
		t.Fatalf("long write: %v", err)
	}
	if strings.Contains(err.Error(), "yyyy") || len(calls) != 1 {
		t.Errorf("long write ran security or echoed the secret: %v %v", calls, err)
	}
	// The plain store still falls back to argv, as Claude Code does.
	k.stdinOnly = false
	if err := k.Set("svc", "ccp", long); err != nil || len(calls) != 2 || calls[1][0] != "add-generic-password" {
		t.Errorf("plain long write: %v %v", calls, err)
	}
}

func TestKeychainStore_ExistsAttributeOnly(t *testing.T) {
	var gotArgs []string
	k := &KeychainStore{
		run: func(_ string, name string, args ...string) (string, string, int, error) {
			if name != securityBin {
				t.Fatalf("binary = %q, want %q", name, securityBin)
			}
			gotArgs = args
			return `"svce"<blob>="gemini"` + "\n", "", 0, nil
		},
	}

	ok, err := k.Exists("gemini", "antigravity")
	if err != nil || !ok {
		t.Fatalf("Exists = %v, %v; want true, nil", ok, err)
	}
	for _, flag := range []string{"-g", "-w"} {
		if slices.Contains(gotArgs, flag) {
			t.Fatalf("Exists passed secret-reading flag %q in %v", flag, gotArgs)
		}
	}
	want := []string{"find-generic-password", "-a", "antigravity", "-s", "gemini"}
	if !slices.Equal(gotArgs, want) {
		t.Errorf("args = %v, want %v", gotArgs, want)
	}

	// Exit 44 (not found) returns false, nil.
	k.run = func(string, string, ...string) (string, string, int, error) {
		return "", "SecKeychainSearchCopyNext: The specified item could not be found in the keychain.", keychainNotFound, nil
	}
	if ok, err := k.Exists("gemini", "antigravity"); err != nil || ok {
		t.Errorf("not found = %v, %v; want false, nil", ok, err)
	}

	// Other non-zero exit returns an error.
	k.run = func(string, string, ...string) (string, string, int, error) {
		return "", "denied", 36, nil
	}
	if ok, err := k.Exists("gemini", "antigravity"); err == nil || ok {
		t.Errorf("error = %v, %v; want false, error", ok, err)
	}

	// Runner error propagates.
	k.run = func(string, string, ...string) (string, string, int, error) {
		return "", "", -1, errors.New("boom")
	}
	if ok, err := k.Exists("gemini", "antigravity"); err == nil || ok {
		t.Errorf("runner error = %v, %v; want false, error", ok, err)
	}
}

func TestKeychainStore_ListServicesAttributeOnly(t *testing.T) {
	var gotArgs []string
	dump := `keychain: "/Users/test/Library/Keychains/login.keychain-db"
version: 512
class: "genp"
attributes:
    "acct"<blob>="test"
    "svce"<blob>="Claude Code-credentials"
keychain: "/Users/test/Library/Keychains/login.keychain-db"
class: "genp"
attributes:
    "acct"<blob>="test"
    "svce"<blob>="Claude Code-credentials-b2c3d4e5"
class: "genp"
attributes:
    "acct"<blob>="other"
    "svce"<blob>="Claude Code-credentials-a15378a4"
class: "genp"
attributes:
    "acct"<blob>="dup"
    "svce"<blob>=0x436c6175646520436f64652d63726564656e7469616c732d6131353337386134  "Claude Code-credentials-a15378a4"
class: "genp"
attributes:
    "svce"<blob>="unrelated-item"
class: "genp"
attributes:
    "svce"<blob>=<unparseable
`
	k := &KeychainStore{
		run: func(_ string, name string, args ...string) (string, string, int, error) {
			if name != securityBin {
				t.Fatalf("binary = %q, want %q", name, securityBin)
			}
			gotArgs = args
			return dump, "", 0, nil
		},
	}

	got, err := k.ListServices("Claude Code-credentials-")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"-d", "-g", "-w"} {
		if slices.Contains(gotArgs, flag) {
			t.Fatalf("ListServices passed %q in %v", flag, gotArgs)
		}
	}
	want := []string{"Claude Code-credentials-a15378a4", "Claude Code-credentials-b2c3d4e5"}
	if !slices.Equal(got, want) {
		t.Errorf("ListServices = %v, want %v", got, want)
	}

	k.run = func(string, string, ...string) (string, string, int, error) {
		return "", "locked", 36, nil
	}
	if _, err := k.ListServices("Claude Code-credentials-"); err == nil {
		t.Error("expected error on non-zero dump-keychain exit")
	}
}

func TestKeychainStore_StdinOnlyExactAccount(t *testing.T) {
	var calls [][]string
	k := NewStdinOnlyKeychainStore("ccp")
	k.run = func(_ string, _ string, args ...string) (string, string, int, error) {
		calls = append(calls, slices.Clone(args))
		return "", "not found", keychainNotFound, nil
	}
	if _, _, found, err := k.Get("ccp-account-token-c1"); err != nil || found {
		t.Fatalf("Get = found=%v err=%v; want false, nil", found, err)
	}
	if len(calls) != 1 {
		t.Fatalf("Get made %d security calls (%v); want 1 with no fallback", len(calls), calls)
	}
	wantGet := []string{"find-generic-password", "-g", "-a", "ccp", "-s", "ccp-account-token-c1"}
	if !slices.Equal(calls[0], wantGet) {
		t.Errorf("Get args = %v, want %v", calls[0], wantGet)
	}

	calls = nil
	if warn, err := k.Delete("ccp-account-token-c1", "ccp"); err != nil || warn != "" {
		t.Fatalf("Delete = %q, %v; want empty, nil", warn, err)
	}
	if len(calls) != 1 {
		t.Fatalf("Delete made %d security calls (%v); want 1 (must not call Get on not-found)", len(calls), calls)
	}
	wantDel := []string{"delete-generic-password", "-s", "ccp-account-token-c1", "-a", "ccp"}
	if !slices.Equal(calls[0], wantDel) {
		t.Errorf("Delete args = %v, want %v", calls[0], wantDel)
	}
}
