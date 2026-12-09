package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func WithEnv(base []string, kv ...string) []string {
	out := make([]string, len(base))
	copy(out, base)
	for _, entry := range kv {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		prefix, replaced := key+"=", false
		for i, existing := range out {
			if strings.HasPrefix(existing, prefix) {
				out[i] = entry
				replaced = true
			}
		}
		if !replaced {
			out = append(out, entry)
		}
	}
	return out
}

const (
	agySettingsFile      = "settings.json"
	AgyForceFileTokenEnv = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"
)

func AgyAppDataDirName(account string) string { return "antigravity-cli-ccp-" + account }

func AgyMainDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "antigravity-cli"), nil
}

func AgyAccountDataDir(account string) (string, error) {
	if err := ValidateAccountName(account); err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", AgyAppDataDirName(account)), nil
}

func AgyTokenPathIn(home, account string) string {
	return filepath.Join(home, ".gemini", AgyAppDataDirName(account), "antigravity-oauth-token")
}

func AgyTokenPath(account string) (string, error) {
	dir, err := AgyAccountDataDir(account)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "antigravity-oauth-token"), nil
}

func IsAgyAccountDir(account, accountDir string) bool {
	b, err := readBinding(accountDir)
	if b.Harness == HarnessAgy {
		return true
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		if dataDir, dErr := AgyAccountDataDir(account); dErr == nil {
			if info, sErr := os.Stat(dataDir); sErr == nil && info.IsDir() {
				if _, cErr := os.Lstat(filepath.Join(accountDir, claudeStateFile)); errors.Is(cErr, os.ErrNotExist) {
					return true
				}
			}
		}
	}
	return false
}

func RelinkAgyAccount(paths *config.Paths, account, profileName string, relink bool) (string, error) {
	_, dir, err := resolveValidAccountTarget(paths, account, profileName)
	if err != nil {
		return "", err
	}
	existing, err := readBinding(dir)
	return relinkAgyAccountDir(dir, account, profileName, existing, err, relink)
}

func relinkAgyAccountDir(dir, account, profileName string, existing accountBinding, err error, relink bool) (string, error) {
	switch {
	case err == nil && existing.Profile == profileName:
		return dir, nil
	case err != nil && !relink:
		return "", fmt.Errorf("%w; fix the file or rerun with --relink", err)
	case !relink:
		return "", fmt.Errorf("account %q is linked to profile %q; close its agy sessions, then rerun with --relink", account, existing.Profile)
	}
	if err := writeAccountBinding(dir, rebound(existing, profileName, HarnessAgy)); err != nil {
		return "", fmt.Errorf("failed to record account binding: %w", err)
	}
	return dir, nil
}

func AgyLaunch(account string) (flagArg string, env []string) {
	return "--app_data_dir=" + AgyAppDataDirName(account), []string{"SSH_CLIENT=ccp 0 0", AgyForceFileTokenEnv + "=1"}
}

func CreateAgyAccount(paths *config.Paths, account, profileName string) (string, error) {
	_, dir, err := resolveValidAccountTarget(paths, account, profileName)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(dir); err == nil {
		bound, _ := AccountProfile(dir)
		return "", fmt.Errorf("account %q already exists (profile %q)", account, bound)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dataDir, err := AgyAccountDataDir(account)
	if err != nil {
		return "", err
	}
	if _, _, err := computeAgySettings(account); err != nil {
		return "", err
	}
	_, dataDirStatErr := os.Stat(dataDir)
	committed, createdDir, createdDataDir := false, false, false
	defer func() {
		if !committed {
			if createdDir {
				os.RemoveAll(dir)
			}
			if createdDataDir {
				os.RemoveAll(dataDir)
			}
		}
	}()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create account folder: %w", err)
	}
	createdDir = true
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create agy data folder: %w", err)
	}
	createdDataDir = dataDirStatErr != nil
	if err := writeAccountBinding(dir, accountBinding{Profile: profileName, Harness: HarnessAgy}); err != nil {
		return "", fmt.Errorf("failed to record account binding: %w", err)
	}
	committed = true
	return dir, nil
}

func AgySessionSettingsPath(paths *config.Paths, account string) (string, error) {
	if err := ValidateAccountName(account); err != nil {
		return "", err
	}
	return filepath.Join(paths.CcpDir, "state", "agy-settings", account+".json"), nil
}

func WriteAgySessionSettings(paths *config.Paths, account string) (string, error) {
	path, err := AgySessionSettingsPath(paths, account)
	if err != nil {
		return "", err
	}
	merged, hasSettings, err := computeAgySettings(account)
	if err != nil {
		return "", err
	}
	if !hasSettings {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "", nil
	}
	if merged, err = withoutMetaKeys(merged); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := writeFileAtomicMode(path, merged, 0o600); err != nil {
		return "", fmt.Errorf("failed to write agy session settings: %w", err)
	}
	return path, nil
}

func withoutMetaKeys(data []byte) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	for k := range m {
		if strings.HasPrefix(k, "$") {
			delete(m, k)
		}
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func computeAgySettings(account string) ([]byte, bool, error) {
	mainDir, err := AgyMainDataDir()
	if err != nil {
		return nil, false, err
	}
	mainPath := filepath.Join(mainDir, agySettingsFile)
	mainData, err := os.ReadFile(mainPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to read %s: %w", mainPath, err)
	}
	acctDir, err := AgyAccountDataDir(account)
	if err != nil {
		return nil, false, err
	}
	acctPath := filepath.Join(acctDir, agySettingsFile)
	acctData, err := os.ReadFile(acctPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("failed to read %s: %w", acctPath, err)
	}
	merged, err := MergeAgySettingsData(mainData, acctData)
	if err != nil {
		return nil, false, fmt.Errorf("failed to merge agy settings: %w", err)
	}
	return merged, true, nil
}

func MergeAgySettingsData(mainData, acctData []byte) ([]byte, error) {
	var mainMap, acctMap map[string]any
	if err := json.Unmarshal(mainData, &mainMap); err != nil {
		return nil, fmt.Errorf("invalid main settings JSON: %w", err)
	}
	if mainMap == nil {
		mainMap = map[string]any{}
	}
	if len(bytes.TrimSpace(acctData)) > 0 {
		if err := json.Unmarshal(acctData, &acctMap); err != nil {
			return nil, fmt.Errorf("invalid account settings JSON: %w", err)
		}
	}
	if acctMap == nil {
		acctMap = map[string]any{}
	}
	result := make(map[string]any, len(mainMap))
	maps.Copy(result, mainMap)
	if merged, ok := mergeSettingsList(mainMap["trustedWorkspaces"], acctMap["trustedWorkspaces"]); ok {
		result["trustedWorkspaces"] = merged
	}
	mainPerm, mainHasPerm := mainMap["permissions"].(map[string]any)
	acctPerm, acctHasPerm := acctMap["permissions"].(map[string]any)
	if mainHasPerm || acctHasPerm {
		permOut := map[string]any{}
		if mainHasPerm {
			maps.Copy(permOut, mainPerm)
		}
		for _, key := range []string{"allow", "deny", "ask"} {
			var mv, av any
			if mainHasPerm {
				mv = mainPerm[key]
			}
			if acctHasPerm {
				av = acctPerm[key]
			}
			if merged, ok := mergeSettingsList(mv, av); ok {
				permOut[key] = merged
			}
		}
		if mainHasPerm || len(permOut) > 0 {
			result["permissions"] = permOut
		}
	}
	out, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func mergeSettingsList(mainVal, acctVal any) ([]any, bool) {
	mainSlice, mainIsList := mainVal.([]any)
	acctSlice, acctIsList := acctVal.([]any)
	if (!mainIsList && len(acctSlice) == 0) || (!mainIsList && !acctIsList) {
		return nil, false
	}
	out := make([]any, 0, len(mainSlice)+len(acctSlice))
	seen := make(map[string]bool, len(mainSlice)+len(acctSlice))
	appendUnique := func(items []any) {
		for _, item := range items {
			raw, err := json.Marshal(item)
			if err != nil {
				continue
			}
			if key := string(raw); !seen[key] {
				seen[key] = true
				out = append(out, item)
			}
		}
	}
	if mainIsList {
		appendUnique(mainSlice)
	}
	if acctIsList {
		appendUnique(acctSlice)
	}
	return out, true
}
