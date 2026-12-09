package source

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type PackageInfo struct {
	ID          string   `toml:"id"`
	Name        string   `toml:"name"`
	Description string   `toml:"description"`
	Registry    string   `toml:"registry"`
	Version     string   `toml:"version"`
	Tags        []string `toml:"tags"`
}

type PackageDetails struct {
	PackageInfo
	DownloadURL  string   `toml:"download_url"`
	ProviderType string   `toml:"provider_type"`
	Ref          string   `toml:"ref"`
	Contents     []string `toml:"contents"`
}

type Source struct {
	Registry  string   `toml:"registry"`
	Provider  string   `toml:"provider"`
	URL       string   `toml:"url"`
	Path      string   `toml:"path"`
	Ref       string   `toml:"ref"`
	Commit    string   `toml:"commit,omitempty"`
	Checksum  string   `toml:"checksum,omitempty"`
	Installed []string `toml:"installed"`
}

type FetchOptions struct {
	Ref      string
	Auth     *AuthConfig
	Headers  map[string]string
	Progress bool
}

type AuthConfig struct {
	Type  string
	Token string
}

type UpdateOptions struct {
	Ref string
	URL string
}

type SourceError struct {
	Op     string
	Source string
	Err    error
}

func (e *SourceError) Error() string {
	if e.Source != "" {
		return fmt.Sprintf("%s %s: %v", e.Op, e.Source, e.Err)
	}
	return fmt.Sprintf("%s: %v", e.Op, e.Err)
}

func (e *SourceError) Unwrap() error { return e.Err }

var (
	ErrSourceNotFound   = fmt.Errorf("source not found")
	ErrSourceExists     = fmt.Errorf("source already exists")
	ErrItemNotFound     = fmt.Errorf("item not found")
	ErrItemExists       = fmt.Errorf("item already exists")
	ErrProviderNotFound = fmt.Errorf("no provider for URL")
	ErrRegistryNotFound = fmt.Errorf("no registry for identifier")
	ErrFetchFailed      = fmt.Errorf("fetch failed")
	ErrUpdateFailed     = fmt.Errorf("update failed")
)

type Behind struct {
	Item  string
	State ItemState
	Gone  bool
}

// FollowUpdate re-links broken shadows whose upstream path moved and reports items left behind.
func (i *Installer) FollowUpdate(sourceID string) (relinked []string, behind []Behind, err error) {
	src, err := i.registry.GetSource(sourceID)
	if err != nil {
		return nil, nil, err
	}
	sourceDir := i.paths.SourceDir(sourceID)
	for _, item := range src.Installed {
		state := i.State(sourceID, item)
		switch state {
		case ItemShadow:
			continue
		case ItemMissing:
			dstPath := filepath.Join(i.paths.HubDir, filepath.FromSlash(item))
			if _, lerr := os.Lstat(dstPath); lerr != nil || !i.IsShadow(dstPath) {
				break
			}
			srcPath, rerr := i.resolveInstalled(sourceDir, item)
			if rerr != nil {
				behind = append(behind, Behind{Item: item, State: state, Gone: true})
				continue
			}
			if err := os.Remove(dstPath); err != nil {
				return relinked, behind, err
			}
			if err := i.linkShadow(srcPath, dstPath); err != nil {
				return relinked, behind, &SourceError{Op: "relink", Source: sourceID, Err: err}
			}
			relinked = append(relinked, item)
			continue
		}
		behind = append(behind, Behind{Item: item, State: state})
	}
	return relinked, behind, nil
}

var gitWebHosts = []string{"github.com/", "gitlab.com/", "bitbucket.org/"}

// ParseGitWebURL splits a Git host blob/tree or raw URL into repoURL, ref, and subPath.
func ParseGitWebURL(raw string) (repoURL, ref, subPath string) {
	scheme, s := "https://", raw
	for _, p := range []string{"https://", "http://"} {
		if strings.HasPrefix(s, p) {
			scheme, s = p, strings.TrimPrefix(s, p)
			break
		}
	}
	if rest, ok := strings.CutPrefix(s, "raw.githubusercontent.com/"); ok {
		if parts := strings.SplitN(rest, "/", 4); len(parts) == 4 && parts[3] != "" {
			return "https://github.com/" + parts[0] + "/" + parts[1], parts[2], parts[3]
		}
		return "", "", ""
	}
	s = strings.Replace(s, "/-/", "/", 1)
	for _, marker := range []string{"/blob/", "/tree/"} {
		repoPart, after, found := strings.Cut(s, marker)
		if !found || !isKnownGitHost(repoPart) || strings.Count(repoPart, "/") < 2 {
			continue
		}
		refAndPath := strings.SplitN(after, "/", 2)
		ref = refAndPath[0]
		if len(refAndPath) == 2 {
			subPath = strings.Trim(refAndPath[1], "/")
		}
		if ref == "" || subPath == "" {
			return "", "", ""
		}
		return scheme + repoPart, ref, subPath
	}
	return "", "", ""
}

func isKnownGitHost(repoPart string) bool {
	for _, h := range gitWebHosts {
		if strings.HasPrefix(repoPart, h) {
			return true
		}
	}
	return false
}
