package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// 'account remove --all' also deletes the session settings ccp passes to agy.
func TestAccountRemove_AllDeletesAgySessionSettings(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	store := &fakeCredStore{items: map[string]fakeCredItem{}}
	setupAgyAccount(t, paths, "a1", "work", "team", true)
	sessionPath, err := profile.AgySessionSettingsPath(paths, "a1")
	if err != nil {
		t.Fatal(err)
	}
	writeFileT := func() {
		os.MkdirAll(filepath.Dir(sessionPath), 0700)
		if err := os.WriteFile(sessionPath, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeFileT()
	installAccountRemoveSeams(t, "darwin", store, nil, &fakeLister{}, &fakeAgyLister{}, false)

	out, err := captureStdout(t, func() error { return runCcp(t, "account", "remove", "a1", "--all", "--force", "--json") })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
		t.Errorf("session settings kept: %v", err)
	}
	var got accountRemoveJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if !slices.Contains(got.Removed, sessionPath) {
		t.Errorf("removed = %v, want it to list %s", got.Removed, sessionPath)
	}
}
