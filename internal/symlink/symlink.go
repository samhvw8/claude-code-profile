package symlink

import (
	"os"
	"path/filepath"
	"strings"
)

type Manager struct{}

func New() *Manager { return &Manager{} }

type Info struct {
	Path, Target      string
	Exists, IsSymlink bool
	IsBroken          bool
	TargetInfo        os.FileInfo
}

func (m *Manager) Create(source, target string) error   { return createSymlink(source, target) }
func (m *Manager) Swap(path, newTarget string) error    { return swapSymlink(path, newTarget) }
func (m *Manager) ReadLink(path string) (string, error) { return os.Readlink(path) }

func (m *Manager) Remove(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return &os.PathError{Op: "remove", Path: path, Err: os.ErrInvalid}
	}
	return os.Remove(path)
}

func (m *Manager) Info(path string) (*Info, error) {
	info := &Info{Path: path}
	linfo, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return info, nil
	}
	if err != nil {
		return nil, err
	}
	info.Exists = true
	info.IsSymlink = linfo.Mode()&os.ModeSymlink != 0
	if info.IsSymlink {
		target, err := os.Readlink(path)
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		info.Target = target
		if targetInfo, err := os.Stat(path); os.IsNotExist(err) {
			info.IsBroken = true
		} else if err == nil {
			info.TargetInfo = targetInfo
		}
	}
	return info, nil
}

func (m *Manager) Validate(path, expectedTarget string) (bool, error) {
	info, err := m.Info(path)
	if err != nil || !info.Exists || !info.IsSymlink {
		return false, err
	}
	absTarget, err := filepath.Abs(info.Target)
	if err != nil {
		return false, err
	}
	absExpected, err := filepath.Abs(expectedTarget)
	if err != nil {
		return false, err
	}
	return absTarget == absExpected, nil
}

func (m *Manager) IsSymlink(path string) (bool, error) {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0, err
}

func RealPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func CreateRelative(linkPath, target string) error {
	if err := os.MkdirAll(filepath.Dir(linkPath), 0755); err != nil {
		return err
	}
	resolvedTarget := filepath.Join(RealPath(filepath.Dir(target)), filepath.Base(target))
	rel, err := filepath.Rel(RealPath(filepath.Dir(linkPath)), resolvedTarget)
	if err != nil {
		return err
	}
	return os.Symlink(rel, linkPath)
}

func Within(path, dir string) bool {
	return strings.HasPrefix(path, filepath.Clean(dir)+string(filepath.Separator))
}

func PointsInto(path, dir string) bool {
	raw, err := os.Readlink(path)
	if err != nil {
		return false
	}
	candidates := []string{raw}
	if !filepath.IsAbs(raw) {
		candidates = []string{
			filepath.Join(filepath.Dir(path), raw),
			filepath.Join(RealPath(filepath.Dir(path)), raw),
		}
	}
	realDir := RealPath(dir)
	for _, target := range candidates {
		target = filepath.Clean(target)
		if Within(target, dir) {
			return true
		}
		if parent, err := filepath.EvalSymlinks(filepath.Dir(target)); err == nil &&
			Within(filepath.Join(parent, filepath.Base(target)), realDir) {
			return true
		}
	}
	return false
}
