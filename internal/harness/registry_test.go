package harness

import "testing"

func TestRegistryAndAccountDrivers(t *testing.T) {
	all := All()
	if len(all) != 6 {
		t.Fatalf("len(All()) = %d, want 6", len(all))
	}
	shimmed := Shimmed()
	if len(shimmed) != 5 {
		t.Fatalf("len(Shimmed()) = %d, want 5", len(shimmed))
	}
	wantAccounts := map[string]bool{"claude": true, "agy": true, "codex": true}
	for _, h := range all {
		hasAcct := h.Account != nil
		if hasAcct != wantAccounts[h.ID] {
			t.Errorf("%s Account!=nil = %v, want %v", h.ID, hasAcct, wantAccounts[h.ID])
		}
		if h.ID != "claude" && h.SessionLaunch == nil {
			t.Errorf("%s missing SessionLaunch", h.ID)
		}
		got, ok := Lookup(h.ID)
		if !ok || got.ID != h.ID {
			t.Errorf("Lookup(%q) = (%+v, %v)", h.ID, got, ok)
		}
	}
	if _, err := Normalize("unknown-cli"); err == nil {
		t.Errorf("Normalize(unknown-cli) succeeded, want error")
	}
}
