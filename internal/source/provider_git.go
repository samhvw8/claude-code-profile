package source

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type GitProvider struct{}

func init() { RegisterProvider(&GitProvider{}) }

func (p *GitProvider) Type() string { return "git" }

func (p *GitProvider) CanHandle(url string) bool {
	for _, pattern := range []string{"github.com/", "gitlab.com/", "bitbucket.org/", ".git", "git@", "git://"} {
		if strings.Contains(url, pattern) {
			return true
		}
	}
	return false
}

func (p *GitProvider) Fetch(ctx context.Context, url, destPath string, opts FetchOptions) error {
	url = normalizeGitURL(url)
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		if err := os.RemoveAll(destPath); err != nil {
			return &SourceError{Op: "git clone", Source: url, Err: fmt.Errorf("failed to clean stale directory: %w", err)}
		}
	}

	args := []string{"clone", "--depth", "1"}
	if opts.Progress && !stdoutIsTerminal() {
		args = append(args, "--quiet")
	}
	if opts.Ref != "" {
		args = append(args, "--branch", opts.Ref)
	}
	args = append(args, "--", url, destPath)

	cmd := exec.CommandContext(ctx, "git", args...)
	if opts.Progress {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	}
	if err := cmd.Run(); err != nil {
		return &SourceError{Op: "git clone", Source: url, Err: err}
	}
	return nil
}

func (p *GitProvider) Update(ctx context.Context, sourcePath string, opts UpdateOptions) (*UpdateResult, error) {
	result := &UpdateResult{}
	if _, err := os.Stat(sourcePath); os.IsNotExist(err) {
		if opts.URL == "" {
			return nil, &SourceError{Op: "git update", Source: sourcePath, Err: fmt.Errorf("source directory missing and no URL to re-clone")}
		}
		if err := p.Fetch(ctx, opts.URL, sourcePath, FetchOptions{Ref: opts.Ref}); err != nil {
			return nil, err
		}
		result.NewCommit = p.getCommit(sourcePath)
		result.Updated = true
		return result, nil
	}
	if !validRef(opts.Ref) {
		return nil, &SourceError{Op: "git update", Source: sourcePath, Err: fmt.Errorf("invalid ref: %q", opts.Ref)}
	}

	result.OldCommit = p.getCommit(sourcePath)
	fetchArgs := []string{"-C", sourcePath, "fetch", "--depth", "1", "origin"}
	if opts.Ref != "" {
		fetchArgs = append(fetchArgs, opts.Ref)
	}
	if output, err := exec.CommandContext(ctx, "git", fetchArgs...).CombinedOutput(); err != nil {
		if detail := strings.TrimSpace(string(output)); detail != "" {
			return nil, &SourceError{Op: "git fetch", Source: sourcePath, Err: fmt.Errorf("%w: %s", err, detail)}
		}
		return nil, &SourceError{Op: "git fetch", Source: sourcePath, Err: err}
	}

	ref := opts.Ref
	if ref == "" {
		ref = "origin/HEAD"
	} else if !strings.HasPrefix(ref, "origin/") {
		ref = "origin/" + ref
	}
	result.NewCommit = p.getRefCommit(sourcePath, ref)
	if result.OldCommit == result.NewCommit {
		return result, nil
	}
	if err := exec.CommandContext(ctx, "git", "-C", sourcePath, "reset", "--hard", ref).Run(); err != nil {
		return nil, &SourceError{Op: "git reset", Source: sourcePath, Err: err}
	}
	result.Updated = true
	return result, nil
}

func (p *GitProvider) getCommit(repoPath string) string { return p.getRefCommit(repoPath, "HEAD") }
func (p *GitProvider) GetCommit(repoPath string) string { return p.getCommit(repoPath) }
func (p *GitProvider) getRefCommit(repoPath, ref string) string {
	out, err := exec.Command("git", "-C", repoPath, "rev-parse", ref).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func normalizeGitURL(url string) string {
	url = strings.TrimSuffix(url, ".git")
	for _, host := range []string{"github.com/", "gitlab.com/", "bitbucket.org/"} {
		if strings.HasPrefix(url, host) {
			url = "https://" + url
			break
		}
	}
	return url + ".git"
}

func stdoutIsTerminal() bool {
	info, err := os.Stdout.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
