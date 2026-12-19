package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgyProfileMismatch(t *testing.T) {
	paths := accountCmdEnv(t, "work", "other")
	statePath := filepath.Join(paths.HordoDir, "state", "agy.json")

	// No sync recorded: nothing to say.
	if msg := agyProfileMismatch(paths, "work"); msg != "" {
		t.Errorf("no state: %q", msg)
	}
	// A state from before the profile record: nothing to say.
	os.MkdirAll(filepath.Dir(statePath), 0755)
	os.WriteFile(statePath, []byte(`{"files":{}}`), 0644)
	if msg := agyProfileMismatch(paths, "work"); msg != "" {
		t.Errorf("old state: %q", msg)
	}

	os.WriteFile(statePath, []byte(`{"files":{},"profile":"work"}`), 0644)
	if msg := agyProfileMismatch(paths, "work"); msg != "" {
		t.Errorf("same profile: %q", msg)
	}
	msg := agyProfileMismatch(paths, "other")
	for _, want := range []string{"holds profile work, not other", "hordo agy sync other"} {
		if !strings.Contains(msg, want) {
			t.Errorf("mismatch message %q lacks %q", msg, want)
		}
	}
}
