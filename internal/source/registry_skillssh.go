package source

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type SkillsShRegistry struct{ client *http.Client }

func init() { RegisterRegistryProvider(&SkillsShRegistry{client: http.DefaultClient}) }

func (r *SkillsShRegistry) baseURL() string {
	if u := config.GetConfig().SkillsSh.BaseURL; u != "" {
		return u
	}
	return "https://skills.sh"
}

func (r *SkillsShRegistry) Name() string { return "skills.sh" }

func (r *SkillsShRegistry) CanHandle(identifier string) bool {
	if strings.HasPrefix(identifier, "skills.sh/") {
		return true
	}
	if strings.HasPrefix(identifier, "github:") || strings.Contains(identifier, "@") {
		return false
	}
	return !strings.Contains(identifier, "://") && !strings.HasSuffix(identifier, ".git")
}

func (r *SkillsShRegistry) Search(ctx context.Context, query string, opts SearchOptions) ([]PackageInfo, error) {
	limit := config.GetConfig().SkillsSh.Limit
	if opts.Limit > 0 {
		limit = opts.Limit
	}
	if limit == 0 {
		limit = 10
	}

	var result struct {
		Skills []struct {
			Slug     string `json:"id"`
			Name     string `json:"name"`
			Source   string `json:"topSource"`
			Installs int    `json:"installs"`
		} `json:"skills"`
	}
	u := fmt.Sprintf("%s/api/search?q=%s&limit=%d", r.baseURL(), url.QueryEscape(query), limit)
	if err := fetchJSON(ctx, r.client, u, nil, "skills.sh search", "", &result); err != nil {
		return nil, err
	}
	packages := make([]PackageInfo, len(result.Skills))
	for i, s := range result.Skills {
		fullPath := s.Source
		if fullPath == "" {
			fullPath = s.Slug
		}
		pkg := fullPath
		if parts := strings.Split(fullPath, "/"); len(parts) >= 2 {
			pkg = parts[0] + "/" + parts[1]
		}
		packages[i] = PackageInfo{
			ID: pkg, Name: s.Name, Description: fmt.Sprintf("%d installs", s.Installs), Registry: "skills.sh",
		}
	}
	return packages, nil
}

func (r *SkillsShRegistry) Get(ctx context.Context, packageID string) (*PackageDetails, error) {
	packageID = strings.TrimPrefix(packageID, "skills.sh/")
	owner, name, ok := strings.Cut(packageID, "/")
	if !ok {
		return nil, &SourceError{Op: "skills.sh get", Err: fmt.Errorf("invalid package ID: %s", packageID)}
	}
	var result struct {
		Slug        string   `json:"slug"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Owner       string   `json:"owner"`
		Version     string   `json:"version"`
		Tags        []string `json:"tags"`
		RepoURL     string   `json:"repo_url"`
		RepoRef     string   `json:"repo_ref"`
		Contents    []string `json:"contents"`
	}
	u := fmt.Sprintf("%s/api/v1/packages/%s/%s", r.baseURL(), owner, name)
	if err := fetchJSON(ctx, r.client, u, nil, "skills.sh get", packageID, &result); err != nil {
		return nil, err
	}
	providerType := "git"
	if !strings.Contains(result.RepoURL, "github.com") && !strings.Contains(result.RepoURL, "gitlab.com") &&
		(strings.HasSuffix(result.RepoURL, ".tar.gz") || strings.HasSuffix(result.RepoURL, ".zip")) {
		providerType = "http"
	}
	return &PackageDetails{
		PackageInfo:  PackageInfo{ID: fmt.Sprintf("%s/%s", result.Owner, result.Slug), Name: result.Name, Description: result.Description, Registry: "skills.sh", Version: result.Version, Tags: result.Tags},
		DownloadURL:  result.RepoURL,
		ProviderType: providerType,
		Ref:          result.RepoRef,
		Contents:     result.Contents,
	}, nil
}
