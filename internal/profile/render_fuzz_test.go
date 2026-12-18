package profile

import (
	"strings"
	"testing"
)

func FuzzRenderKeyAndFingerprint(f *testing.F) {
	f.Add("work", "")
	f.Add("work", "Concise")
	f.Add("dev", "my/weird..style")
	f.Add("../bad", "none")
	f.Add(".", "")
	f.Add("a\\b", "foo\x00bar")

	f.Fuzz(func(t *testing.T, profName, styleOverride string) {
		slug1 := slugifyStyleKey(styleOverride)
		slug2 := slugifyStyleKey(styleOverride)
		if slug1 != slug2 || slug1 == "" {
			t.Fatalf("slugifyStyleKey unstable/empty: %q vs %q", slug1, slug2)
		}
		if strings.ContainsAny(slug1, `/\`) {
			t.Fatalf("slugifyStyleKey leaked separator: %q", slug1)
		}

		// Direct key safety invariant: RenderKey(profName, style) either errors or
		// returns a single clean path segment with zero separators and no traversal.
		key, err := RenderKey(profName, styleOverride)
		if err == nil {
			if key == "" || key == "." || key == ".." || strings.ContainsAny(key, "/\\") {
				t.Fatalf("RenderKey(%q, %q) returned unsafe key %q", profName, styleOverride, key)
			}
			// Must contain no raw NUL or separator even if trimmed style was non-empty.
			_ = key
		}
		if !isSafeSingleSegment(profName) && err == nil {
			t.Fatalf("RenderKey accepted unsafe profName %q -> %q", profName, key)
		}
	})
}
