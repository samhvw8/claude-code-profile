package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
)

// doctor reports an agy account whose login file is much older than its last
// start: agy refreshes an hourly token when it starts on the account's own
// login, so such a start ran on another login (agy 1.5.16+ with SSH_CLIENT only).
func TestAccountNotes_AgyLoginNotRefreshedByLastStart(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	dir, _, tokenPath := setupAgyAccount(t, paths, "a1", "work", "", true)
	now := time.Now()
	setTimes := func(token, used time.Time) {
		t.Helper()
		if err := os.Chtimes(tokenPath, token, token); err != nil {
			t.Fatal(err)
		}
		if err := accountusage.Touch(dir, used); err != nil {
			t.Fatal(err)
		}
	}
	note := func() string { return strings.Join(accountNotes(paths), "\n") }

	// Token refreshed three days before the last start: reported.
	setTimes(now.Add(-72*time.Hour), now)
	got := note()
	for _, want := range []string{"agy account a1", "another login", "ccp run --account a1"} {
		if !strings.Contains(got, want) {
			t.Errorf("note missing %q:\n%s", want, got)
		}
	}

	// Token still valid at the last start (30 minutes old): no note.
	setTimes(now.Add(-30*time.Minute), now)
	if got := note(); strings.Contains(got, "another login") {
		t.Errorf("fresh token reported:\n%s", got)
	}

	// Token written after the start (the normal refresh): no note.
	setTimes(now, now.Add(-time.Minute))
	if got := note(); strings.Contains(got, "another login") {
		t.Errorf("refreshed token reported:\n%s", got)
	}

	// Never started through ccp: no note.
	setTimes(now.Add(-72*time.Hour), now)
	if err := os.Remove(filepath.Join(dir, accountusage.LastUsedFile)); err != nil {
		t.Fatal(err)
	}
	if got := note(); strings.Contains(got, "another login") {
		t.Errorf("never-started account reported:\n%s", got)
	}

	// Signed out (no token file): no note; 'not logged in' covers it.
	setTimes(now.Add(-72*time.Hour), now)
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	if err := accountusage.Touch(dir, now); err != nil {
		t.Fatal(err)
	}
	if got := note(); strings.Contains(got, "another login") {
		t.Errorf("signed-out account reported:\n%s", got)
	}
}
