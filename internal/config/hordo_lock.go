package config

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

const (
	HordoLockVersion = 1
	hordoLockHeader  = "# Written by hordo: the version each source in hordo.toml is locked to.\n# Do not edit by hand; 'hordo source update' (or 'hordo project update' for a project) moves it.\n\n"
)

type HordoLock struct {
	Version int                     `toml:"version"`
	Sources map[string]LockedSource `toml:"sources,omitempty"`
}

type LockedSource struct {
	Commit   string `toml:"commit,omitempty"`
	Checksum string `toml:"checksum,omitempty"`
}

func HordoLockPath(hordoDir string) string {
	dir := hordoDir
	if real, err := filepath.EvalSymlinks(filepath.Join(hordoDir, "hordo.toml")); err == nil {
		dir = filepath.Dir(real)
	} else if real, err := filepath.EvalSymlinks(filepath.Join(hordoDir, "ccp.toml")); err == nil {
		dir = filepath.Dir(real)
	}
	return filepath.Join(dir, "hordo.lock")
}

func LoadHordoLock(hordoDir string) (*HordoLock, error) {
	lock := &HordoLock{Version: HordoLockVersion, Sources: map[string]LockedSource{}}
	lockPath := HordoLockPath(hordoDir)
	data, err := os.ReadFile(lockPath)
	if os.IsNotExist(err) {
		legacyPath := filepath.Join(filepath.Dir(lockPath), "ccp.lock")
		data, err = os.ReadFile(legacyPath)
		if os.IsNotExist(err) && filepath.Dir(lockPath) != hordoDir {
			data, err = os.ReadFile(filepath.Join(hordoDir, "ccp.lock"))
		}
	}
	if err != nil {
		if os.IsNotExist(err) {
			return lock, nil
		}
		return nil, err
	}
	if err := toml.Unmarshal(data, lock); err != nil {
		return nil, err
	}
	if lock.Sources == nil {
		lock.Sources = map[string]LockedSource{}
	}
	return lock, nil
}

func (l *HordoLock) Save(hordoDir string) error {
	path := HordoLockPath(hordoDir)
	if len(l.Sources) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	l.Version = HordoLockVersion
	data, err := toml.Marshal(l)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(hordoLockHeader), data...), 0644)
}
