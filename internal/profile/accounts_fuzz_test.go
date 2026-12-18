package profile

import (
	"path/filepath"
	"strings"
	"testing"
)

func FuzzValidateNamesAndCodexRenderDir(f *testing.F) {
	f.Add("work", "acct-1", "pool_a", "auto:pool_a", "/tmp/codex-acct-1-render-12345678")
	f.Add("../evil", ".hidden", "-dash", "auto:", "/Users/test/.ccp/state/render/codex-a1")
	f.Add("", "a/b", "p\\q", "auto:../bad", "plain-dir")
	f.Add("dev\x00x", "normal", "pool", "acct", "/codex-foo")

	f.Fuzz(func(t *testing.T, profName, acctName, poolName, autoInput, codexDir string) {
		for _, tc := range []struct {
			kind string
			val  string
			err  error
		}{
			{"profile", profName, ValidateProfileName(profName)},
			{"account", acctName, ValidateAccountName(acctName)},
			{"pool", poolName, ValidatePoolName(poolName)},
		} {
			if tc.err == nil {
				if tc.val == "" {
					t.Fatalf("%s validator accepted empty name", tc.kind)
				}
				if strings.ContainsAny(tc.val, "/\\\x00") || tc.val == "." || tc.val == ".." || strings.HasPrefix(tc.val, "-") || strings.HasPrefix(tc.val, ".") {
					t.Fatalf("%s validator accepted unsafe name %q", tc.kind, tc.val)
				}
				if filepath.Base(tc.val) != tc.val {
					t.Fatalf("%s validator accepted multi-component name %q", tc.kind, tc.val)
				}
			}
		}

		isAuto, parsedPool, err := ParseAutoAccount(autoInput)
		if err == nil && isAuto && parsedPool != "" {
			if pErr := ValidatePoolName(parsedPool); pErr != nil {
				t.Fatalf("ParseAutoAccount(%q) accepted pool %q rejected by ValidatePoolName: %v", autoInput, parsedPool, pErr)
			}
		}

		if acct, ok := CodexRenderDirAccount(codexDir); ok {
			if acct == "" {
				t.Fatalf("CodexRenderDirAccount(%q) returned ok=true with empty acct", codexDir)
			}
			if strings.ContainsAny(acct, "/\\\x00") {
				t.Fatalf("CodexRenderDirAccount(%q) returned acct with separator/NUL: %q", codexDir, acct)
			}
		}
	})
}
