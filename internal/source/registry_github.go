package source

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const githubAPIBase = "https://api.github.com"

type GitHubRegistry struct {
	baseURL string
	client  *http.Client
	token   string
}

func init() {
	RegisterRegistryProvider(&GitHubRegistry{baseURL: githubAPIBase, client: http.DefaultClient})
}

func (r *GitHubRegistry) Name() string { return "github" }

func (r *GitHubRegistry) CanHandle(identifier string) bool {
	if strings.HasPrefix(identifier, "github:") {
		return true
	}
	return strings.Contains(identifier, "@") && strings.Contains(identifier, "/") &&
		!strings.Contains(identifier, "://") && !strings.Contains(identifier, ".com")
}

func (r *GitHubRegistry) headers() map[string]string {
	h := map[string]string{"Accept": "application/vnd.github.v3+json"}
	if r.token != "" {
		h["Authorization"] = "token " + r.token
	}
	return h
}

func (r *GitHubRegistry) Search(ctx context.Context, query string, opts SearchOptions) ([]PackageInfo, error) {
	cfg := config.GetConfig()
	topics := cfg.GitHub.Topics
	if len(topics) == 0 {
		topics = []string{"agent-skills", "claude-code", "claude-skills", "awesome-skills", "claude-plugin"}
	}
	perPage := cfg.GitHub.PerPage
	if perPage == 0 {
		perPage = 10
	}

	seen := make(map[string]bool)
	var packages []PackageInfo
	for _, topic := range topics {
		results, err := r.doSearch(ctx, fmt.Sprintf("%s topic:%s", query, topic), perPage)
		if err != nil {
			continue
		}
		for _, pkg := range results {
			if !seen[pkg.ID] {
				seen[pkg.ID] = true
				packages = append(packages, pkg)
			}
		}
	}
	limit := 20
	if opts.Limit > 0 {
		limit = opts.Limit
	}
	if len(packages) > limit {
		packages = packages[:limit]
	}
	return packages, nil
}

func (r *GitHubRegistry) doSearch(ctx context.Context, searchQuery string, perPage int) ([]PackageInfo, error) {
	baseURL, _ := url.Parse(fmt.Sprintf("%s/search/repositories", r.baseURL))
	q := baseURL.Query()
	q.Set("q", searchQuery)
	q.Set("sort", "stars")
	q.Set("per_page", fmt.Sprintf("%d", perPage))
	baseURL.RawQuery = q.Encode()

	var result struct {
		Items []struct {
			FullName    string   `json:"full_name"`
			Description string   `json:"description"`
			Topics      []string `json:"topics"`
			HTMLURL     string   `json:"html_url"`
		} `json:"items"`
	}
	if err := fetchJSON(ctx, r.client, baseURL.String(), r.headers(), "github search", "", &result); err != nil {
		return nil, err
	}
	packages := make([]PackageInfo, len(result.Items))
	for i, item := range result.Items {
		packages[i] = PackageInfo{
			ID: item.FullName, Name: item.FullName, Description: item.Description,
			Registry: "github", Tags: item.Topics,
		}
	}
	return packages, nil
}

func (r *GitHubRegistry) Get(ctx context.Context, packageID string) (*PackageDetails, error) {
	packageID = strings.TrimPrefix(packageID, "github:")
	packageID, requestedRef, _ := strings.Cut(packageID, "@")

	var result struct {
		FullName      string   `json:"full_name"`
		Description   string   `json:"description"`
		Topics        []string `json:"topics"`
		HTMLURL       string   `json:"html_url"`
		CloneURL      string   `json:"clone_url"`
		DefaultBranch string   `json:"default_branch"`
	}
	u := fmt.Sprintf("%s/repos/%s", r.baseURL, packageID)
	if err := fetchJSON(ctx, r.client, u, r.headers(), "github get", packageID, &result); err != nil {
		return nil, err
	}
	ref := result.DefaultBranch
	if requestedRef != "" {
		ref = requestedRef
	}
	return &PackageDetails{
		PackageInfo:  PackageInfo{ID: result.FullName, Name: result.FullName, Description: result.Description, Registry: "github", Tags: result.Topics},
		DownloadURL:  result.CloneURL,
		ProviderType: "git",
		Ref:          ref,
	}, nil
}
