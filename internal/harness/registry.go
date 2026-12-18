package harness

import (
	"fmt"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// SyncSummary captures the result of mirroring or tearing down a profile in a harness.
type SyncSummary struct {
	Root         string
	Written      []string
	Linked       []string
	Removed      []string
	Edited       []string
	Occupied     []string
	Skipped      []string
	Style        []string
	Notes        []string
	Hooks        []string
	MCP          []string
	Commands     []string
	Instructions string
}

// HasChanges reports whether Sync or Follow produced or noticed any delta.
func (s SyncSummary) HasChanges() bool {
	return len(s.Written)+len(s.Linked)+len(s.Removed)+len(s.Edited)+
		len(s.Occupied)+len(s.Skipped)+len(s.Style)+len(s.Notes)+
		len(s.Hooks)+len(s.MCP)+len(s.Commands) > 0
}

// LaunchOptions passes per-invocation settings to a harness SessionLaunch driver.
type LaunchOptions struct {
	Account       string
	StyleOverride string
	SettingsPath  string
	UserArgs      []string
	BaseEnv       []string
}

// SessionLaunchResult holds CLI flags, env additions/removals, and rendered dir.
type SessionLaunchResult struct {
	Flags      []string
	Env        []string
	UnsetEnv   []string
	UsedRender string
}

// AccountDriver describes how a harness stores and creates named accounts.
// Harnesses without native accounts (opencode, omp, pi) leave Account == nil.
type AccountDriver struct {
	Profileless bool
	TokenPath   func(*config.Paths, string) string
	DataDir     func(string) (string, error)
	Create      func(*config.Paths, string) (string, error)
}

// Harness composes one supported AI coding CLI from shared config/tree bricks
// and optional AccountDriver behavior.
type Harness struct {
	ID            string
	Binary        string
	EnvProfileVar string
	GlobalDir     func(*config.Paths) string
	OptedIn       func(*config.Paths) bool
	SyncedProfile func(*config.Paths) string
	Sync          func(*config.Paths, *profile.Profile) (SyncSummary, error)
	Follow        func(*config.Paths, *profile.Profile) (SyncSummary, bool, error)
	Remove        func(*config.Paths) (SyncSummary, error)
	SessionLaunch func(*config.Paths, *profile.Profile, LaunchOptions) (SessionLaunchResult, error)
	Account       *AccountDriver
}

var registry = []*Harness{
	claudeHarness,
	agyHarness,
	codexHarness,
	opencodeHarness,
	ompHarness,
	piHarness,
}

var byID = func() map[string]*Harness {
	m := make(map[string]*Harness, len(registry))
	for _, h := range registry {
		m[h.ID] = h
	}
	return m
}()

// All returns every supported harness in canonical order.
func All() []*Harness {
	out := make([]*Harness, len(registry))
	copy(out, registry)
	return out
}

// Shimmed returns the non-Claude harnesses managed by global PATH shims.
func Shimmed() []*Harness {
	out := make([]*Harness, 0, len(registry)-1)
	for _, h := range registry {
		if h.ID != profile.HarnessClaude {
			out = append(out, h)
		}
	}
	return out
}

// Lookup returns the registered harness for id (case-insensitive).
func Lookup(id string) (*Harness, bool) {
	h, ok := byID[strings.ToLower(strings.TrimSpace(id))]
	return h, ok
}

// Normalize validates and returns the harness matching raw.
func Normalize(raw string) (*Harness, error) {
	if h, ok := Lookup(raw); ok {
		return h, nil
	}
	return nil, fmt.Errorf("unknown harness %q (valid: claude, agy, codex, opencode, omp, pi)", raw)
}
