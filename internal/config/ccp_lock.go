package config

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

const (
	CcpLockVersion = 1
	ccpLockHeader  = "# Written by ccp: the version each source in ccp.toml is locked to.\n# Do not edit by hand; 'ccp source update' (or 'ccp project update' for a project) moves it.\n\n"
)

type CcpLock struct {
	Version int                     `toml:"version"`
	Sources map[string]LockedSource `toml:"sources,omitempty"`
}

type LockedSource struct {
	Commit   string `toml:"commit,omitempty"`
	Checksum string `toml:"checksum,omitempty"`
}

func CcpLockPath(ccpDir string) string {
	dir := ccpDir
	if real, err := filepath.EvalSymlinks(filepath.Join(ccpDir, "ccp.toml")); err == nil {
		dir = filepath.Dir(real)
	}
	return filepath.Join(dir, "ccp.lock")
}

func LoadCcpLock(ccpDir string) (*CcpLock, error) {
	lock := &CcpLock{Version: CcpLockVersion, Sources: map[string]LockedSource{}}
	data, err := os.ReadFile(CcpLockPath(ccpDir))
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

func (l *CcpLock) Save(ccpDir string) error {
	path := CcpLockPath(ccpDir)
	if len(l.Sources) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	l.Version = CcpLockVersion
	data, err := toml.Marshal(l)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(ccpLockHeader), data...), 0644)
}
