package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type Provider interface {
	Type() string
	Fetch(ctx context.Context, url string, destPath string, opts FetchOptions) error
	Update(ctx context.Context, sourcePath string, opts UpdateOptions) (*UpdateResult, error)
	CanHandle(url string) bool
}

type UpdateResult struct {
	Updated   bool
	OldCommit string
	NewCommit string
}

var (
	providers         = make(map[string]Provider)
	registryProviders = make(map[string]RegistryProvider)
)

func RegisterProvider(p Provider)                   { providers[p.Type()] = p }
func GetProvider(t string) Provider                 { return providers[t] }
func RegisterRegistryProvider(r RegistryProvider)   { registryProviders[r.Name()] = r }
func GetRegistryProvider(n string) RegistryProvider { return registryProviders[n] }
func DefaultRegistry() RegistryProvider             { return registryProviders["skills.sh"] }

func DetectProvider(url string) Provider {
	for _, p := range providers {
		if p.CanHandle(url) {
			return p
		}
	}
	return nil
}

type RegistryProvider interface {
	Name() string
	Search(ctx context.Context, query string, opts SearchOptions) ([]PackageInfo, error)
	Get(ctx context.Context, packageID string) (*PackageDetails, error)
	CanHandle(identifier string) bool
}

type SearchOptions struct {
	Limit  int
	Types  []string
	SortBy string
}

func DetectRegistry(identifier string) RegistryProvider {
	for _, r := range registryProviders {
		if r.CanHandle(identifier) {
			return r
		}
	}
	return nil
}

type ManualRegistry struct{}

func init() { RegisterRegistryProvider(&ManualRegistry{}) }

func (r *ManualRegistry) Name() string          { return "manual" }
func (r *ManualRegistry) CanHandle(string) bool { return false }
func (r *ManualRegistry) Search(context.Context, string, SearchOptions) ([]PackageInfo, error) {
	return nil, fmt.Errorf("manual registry does not support search")
}
func (r *ManualRegistry) Get(context.Context, string) (*PackageDetails, error) {
	return nil, fmt.Errorf("manual registry does not support get")
}

func fetchJSON(ctx context.Context, client *http.Client, rawURL string, headers map[string]string, op, sourceID string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return &SourceError{Op: op, Source: sourceID, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return &SourceError{Op: op, Source: sourceID, Err: ErrSourceNotFound}
	}
	if resp.StatusCode != http.StatusOK {
		return &SourceError{Op: op, Source: sourceID, Err: fmt.Errorf("status %d", resp.StatusCode)}
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}
