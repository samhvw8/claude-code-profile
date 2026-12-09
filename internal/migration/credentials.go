package migration

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
)

const (
	keychainService    = "Claude Code-credentials"
	keychainNotFound   = 44
	securityBin        = "/usr/bin/security"
	maxSecurityLine    = 4000
	maxKeychainDeletes = 10
)

// ConfigDirHash returns the first 8 hex digits of sha256(dir).
func ConfigDirHash(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:])[:8]
}

// KeychainServiceFor returns the Keychain service name Claude Code uses for a config folder.
func KeychainServiceFor(dir string, global bool) string {
	if global {
		return keychainService
	}
	return keychainService + "-" + ConfigDirHash(dir)
}

func LoginLocation(goos, dir string) string {
	if goos == "darwin" {
		return fmt.Sprintf("Keychain item %q", KeychainServiceFor(dir, false))
	}
	return filepath.Join(dir, ".credentials.json")
}

func LoginKey(goos, dir string) string {
	if goos == "darwin" {
		return KeychainServiceFor(dir, false)
	}
	return filepath.Join(dir, ".credentials.json")
}

func NewCredentialStore(goos string) (CredentialStore, error) {
	switch goos {
	case "darwin":
		return NewKeychainStore(), nil
	case "linux":
		return FileStore{}, nil
	}
	return nil, fmt.Errorf("reading Claude Code logins is not supported on %s", goos)
}

// ClaudeLogin is the claude.ai OAuth login in a credential secret.
type ClaudeLogin struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresAt    int64  `json:"expiresAt"`
}

func ParseLogin(secret []byte) (ClaudeLogin, bool) {
	var s struct {
		Oauth *ClaudeLogin `json:"claudeAiOauth"`
	}
	if json.Unmarshal(secret, &s) != nil || s.Oauth == nil || (s.Oauth.AccessToken == "" && s.Oauth.RefreshToken == "") {
		return ClaudeLogin{}, false
	}
	return *s.Oauth, true
}

func HasLogin(secret []byte) bool {
	if !json.Valid(secret) {
		return len(bytes.TrimSpace(secret)) > 0
	}
	_, ok := ParseLogin(secret)
	return ok
}

func loginPart(secret []byte) ([]byte, bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(secret, &obj) != nil {
		return nil, false
	}
	raw, ok := obj["claudeAiOauth"]
	if !ok || string(raw) == "null" {
		return nil, false
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func sameLogin(a, b []byte) bool {
	if la, okA := loginPart(a); okA {
		if lb, okB := loginPart(b); okB {
			return bytes.Equal(la, lb)
		}
	}
	return bytes.Equal(a, b)
}

func mergeLogin(target, src []byte) ([]byte, error) {
	var t, s map[string]json.RawMessage
	if json.Unmarshal(target, &t) != nil || t == nil {
		return nil, fmt.Errorf("the account's credential is not a JSON object")
	}
	if json.Unmarshal(src, &s) != nil || s == nil {
		return nil, fmt.Errorf("the source credential is not a JSON object")
	}
	if tm, ok := t["mcpOAuth"]; ok {
		merged := map[string]json.RawMessage{}
		for _, raw := range []json.RawMessage{s["mcpOAuth"], tm} {
			var m map[string]json.RawMessage
			if len(raw) > 0 && json.Unmarshal(raw, &m) == nil {
				for k, v := range m {
					merged[k] = v
				}
			}
		}
		out, err := json.Marshal(merged)
		if err != nil {
			return nil, err
		}
		s["mcpOAuth"] = out
	}
	return json.Marshal(s)
}

type CredentialStore interface {
	Get(key string) (secret []byte, acct string, found bool, err error)
	Set(key, acct string, secret []byte) error
	Delete(key, acct string) (warning string, err error)
}

type KeychainInspector interface {
	Exists(service, acct string) (bool, error)
	ListServices(prefix string) ([]string, error)
}

type commandRunner func(stdin, name string, args ...string) (stdout, stderr string, code int, err error)

func execRunner(stdin, name string, args ...string) (string, string, int, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out.String(), errOut.String(), exitErr.ExitCode(), nil
	}
	if err != nil {
		return "", "", -1, err
	}
	return out.String(), errOut.String(), 0, nil
}

// KeychainStore is the macOS login Keychain accessed via /usr/bin/security.
type KeychainStore struct {
	run          commandRunner
	user         string
	stdinOnly    bool
	exactAccount bool
	useCache     bool
}

func NewKeychainStore() *KeychainStore {
	return &KeychainStore{run: execRunner, user: currentUser(), useCache: true}
}

func NewStdinOnlyKeychainStore(acct string) *KeychainStore {
	return &KeychainStore{run: execRunner, user: acct, stdinOnly: true, exactAccount: true, useCache: true}
}

func currentUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

func (k *KeychainStore) Get(service string) ([]byte, string, bool, error) {
	if k.exactAccount {
		if k.user == "" {
			return nil, "", false, errors.New("exact-account Keychain store requires an account name")
		}
		return k.find(service, "-a", k.user)
	}
	if k.user != "" {
		if secret, acct, found, err := k.find(service, "-a", k.user); err != nil || found {
			return secret, acct, found, err
		}
	}
	return k.find(service)
}

func (k *KeychainStore) find(service string, extra ...string) ([]byte, string, bool, error) {
	args := append(append([]string{"find-generic-password", "-g"}, extra...), "-s", service)
	out, errOut, code, err := k.run("", securityBin, args...)
	if err != nil || code == keychainNotFound {
		return nil, "", false, err
	}
	if code != 0 {
		return nil, "", false, fmt.Errorf("security find-generic-password -s %q: exit %d: %s", service, code, strings.TrimSpace(errOut))
	}
	var acct string
	for line := range strings.SplitSeq(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), `"acct"<blob>=`); ok {
			if acct, err = parseKeychainValue(v); err != nil {
				return nil, "", false, fmt.Errorf("account of %q: %w", service, err)
			}
		}
	}
	for line := range strings.SplitSeq(errOut, "\n") {
		if v, ok := strings.CutPrefix(line, "password: "); ok {
			s, err := parseKeychainValue(v)
			if err != nil {
				return nil, "", false, fmt.Errorf("password of %q: %w", service, err)
			}
			return []byte(s), acct, true, nil
		}
	}
	return nil, "", false, fmt.Errorf("security printed no password for %q", service)
}

func parseKeychainValue(v string) (string, error) {
	v = strings.TrimRight(v, "\r")
	switch {
	case v == "<NULL>" || v == "":
		return "", nil
	case strings.HasPrefix(v, "0x"):
		h, _, _ := strings.Cut(v[2:], " ")
		b, err := hex.DecodeString(h)
		if err != nil {
			return "", fmt.Errorf("bad hex value (%d bytes)", len(v))
		}
		return string(b), nil
	case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
		return v[1 : len(v)-1], nil
	}
	return "", fmt.Errorf("unrecognized value (%d bytes)", len(v))
}

func (k *KeychainStore) Set(service, acct string, secret []byte) error {
	for _, s := range []string{service, acct} {
		if strings.ContainsAny(s, "\"\\\n\r") {
			return fmt.Errorf("refusing Keychain value with quotes or newlines: %q", s)
		}
	}
	hexSecret := hex.EncodeToString(secret)
	line := fmt.Sprintf("add-generic-password -U -a \"%s\" -s \"%s\" -X %s\n", acct, service, hexSecret)
	if len(line) > maxSecurityLine && k.stdinOnly {
		return fmt.Errorf("secret for %q is too long for security -i (%d bytes); refusing to pass it in argv", service, len(secret))
	}
	var out, errOut string
	var code int
	var err error
	if len(line) > maxSecurityLine {
		out, errOut, code, err = k.run("", securityBin, "add-generic-password", "-U", "-a", acct, "-s", service, "-X", hexSecret)
	} else {
		out, errOut, code, err = k.run(line, securityBin, "-i")
	}
	if err != nil {
		return err
	}
	if code != 0 || strings.Contains(out+errOut, "returned") {
		status := fmt.Sprintf("exit %d", code)
		for l := range strings.SplitSeq(out+errOut, "\n") {
			if _, n, ok := strings.Cut(l, "returned "); ok {
				status = "returned " + strings.TrimSpace(n)
			}
		}
		return fmt.Errorf("security add-generic-password -s %q failed: %s", service, status)
	}
	return nil
}

func (k *KeychainStore) Delete(service, acct string) (string, error) {
	for range maxKeychainDeletes {
		_, errOut, code, err := k.run("", securityBin, "delete-generic-password", "-s", service, "-a", acct)
		if err != nil {
			return "", err
		}
		if code == keychainNotFound {
			if k.exactAccount {
				return "", nil
			}
			_, other, found, err := k.Get(service)
			if err != nil || !found {
				return "", err
			}
			return fmt.Sprintf("Keychain still holds %q for account %q; left as is", service, other), nil
		}
		if code != 0 {
			return "", fmt.Errorf("security delete-generic-password -s %q -a %q: exit %d: %s", service, acct, code, strings.TrimSpace(errOut))
		}
	}
	return "", fmt.Errorf("Keychain %q for account %q still present after %d deletes", service, acct, maxKeychainDeletes)
}

func (k *KeychainStore) Exists(service, acct string) (bool, error) {
	args := []string{"find-generic-password"}
	if acct != "" {
		args = append(args, "-a", acct)
	}
	_, errOut, code, err := k.run("", securityBin, append(args, "-s", service)...)
	if err != nil || code == keychainNotFound {
		return false, err
	}
	if code != 0 {
		return false, fmt.Errorf("security find-generic-password -s %q: exit %d: %s", service, code, strings.TrimSpace(errOut))
	}
	return true, nil
}

// ListServices lists generic password service names from an attribute-only keychain dump.
func (k *KeychainStore) ListServices(prefix string) ([]string, error) {
	var loginKC string
	var kcInfo os.FileInfo
	if k.useCache && prefix != "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cand := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
			if info, err := os.Stat(cand); err == nil {
				loginKC, kcInfo = cand, info
				if cached, ok := readKeychainServicesCache(cand, info, prefix); ok {
					return cached, nil
				}
			}
		}
	}

	args := []string{"dump-keychain"}
	if loginKC != "" {
		args = append(args, loginKC)
	}
	out, errOut, code, err := k.run("", securityBin, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("security dump-keychain: exit %d: %s", code, strings.TrimSpace(errOut))
	}
	seen := map[string]bool{}
	var services []string
	for line := range strings.SplitSeq(out, "\n") {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), `"svce"<blob>=`)
		if !ok {
			continue
		}
		svc, err := parseKeychainValue(v)
		if err != nil || svc == "" || (prefix != "" && !strings.HasPrefix(svc, prefix)) || seen[svc] {
			continue
		}
		seen[svc] = true
		services = append(services, svc)
	}
	sort.Strings(services)
	if loginKC != "" && kcInfo != nil {
		writeKeychainServicesCache(loginKC, kcInfo, prefix, services)
	}
	return services, nil
}

type keychainServicesCache struct {
	KeychainPath string   `json:"keychain_path"`
	Size         int64    `json:"size"`
	ModTimeNano  int64    `json:"mod_time_nano"`
	Prefix       string   `json:"prefix"`
	Services     []string `json:"services"`
}

func keychainCachePath() string {
	ccpDir := os.Getenv("CCP_DIR")
	if ccpDir == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		ccpDir = filepath.Join(home, ".ccp")
	}
	return filepath.Join(ccpDir, "state", "keychain-services-cache.json")
}

func readKeychainServicesCache(kcPath string, info os.FileInfo, prefix string) ([]string, bool) {
	cp := keychainCachePath()
	data, err := os.ReadFile(cp)
	if cp == "" || err != nil {
		return nil, false
	}
	var c keychainServicesCache
	if json.Unmarshal(data, &c) != nil ||
		c.KeychainPath != kcPath || c.Size != info.Size() || c.ModTimeNano != info.ModTime().UnixNano() || c.Prefix != prefix {
		return nil, false
	}
	return c.Services, true
}

func writeKeychainServicesCache(kcPath string, info os.FileInfo, prefix string, services []string) {
	cp := keychainCachePath()
	if cp == "" || os.MkdirAll(filepath.Dir(cp), 0755) != nil {
		return
	}
	data, err := json.Marshal(keychainServicesCache{
		KeychainPath: kcPath,
		Size:         info.Size(),
		ModTimeNano:  info.ModTime().UnixNano(),
		Prefix:       prefix,
		Services:     services,
	})
	if err == nil {
		_ = writeFileAtomic(cp, data, 0600)
	}
}

type FileStore struct{}

func (FileStore) Get(path string) ([]byte, string, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", false, nil
	}
	return data, "", err == nil, err
}

func (FileStore) Set(path, _ string, secret []byte) error {
	return writeFileAtomic(path, secret, 0600)
}

func (FileStore) Delete(path, _ string) (string, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return "", nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".ccp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
