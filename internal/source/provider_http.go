package source

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type HTTPProvider struct{}

func init() { RegisterProvider(&HTTPProvider{}) }

func (p *HTTPProvider) Type() string { return "http" }

func (p *HTTPProvider) CanHandle(url string) bool {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return false
	}
	lower := strings.ToLower(url)
	return strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") || strings.HasSuffix(lower, ".zip")
}

func (p *HTTPProvider) Fetch(ctx context.Context, url, destPath string, opts FetchOptions) error {
	tmpFile, err := os.CreateTemp("", "ccp-download-*")
	if err != nil {
		return &SourceError{Op: "http download", Source: url, Err: err}
	}
	defer os.Remove(tmpFile.Name())
	defer tmpFile.Close()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return &SourceError{Op: "http download", Source: url, Err: err}
	}
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return &SourceError{Op: "http download", Source: url, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &SourceError{Op: "http download", Source: url, Err: fmt.Errorf("status %d", resp.StatusCode)}
	}
	if _, err := io.Copy(io.MultiWriter(tmpFile, sha256.New()), resp.Body); err != nil {
		return &SourceError{Op: "http download", Source: url, Err: err}
	}
	if _, err := tmpFile.Seek(0, 0); err != nil {
		return &SourceError{Op: "http extract", Source: url, Err: err}
	}
	if err := os.MkdirAll(destPath, 0755); err != nil {
		return &SourceError{Op: "http extract", Source: url, Err: err}
	}
	lower := strings.ToLower(url)
	if strings.HasSuffix(lower, ".zip") {
		err = extractZip(tmpFile.Name(), destPath)
	} else {
		err = extractTarGz(tmpFile, destPath)
	}
	if err != nil {
		return &SourceError{Op: "http extract", Source: url, Err: err}
	}
	return nil
}

func (p *HTTPProvider) Update(context.Context, string, UpdateOptions) (*UpdateResult, error) {
	return &UpdateResult{Updated: false}, nil
}

func stripTopDir(name, topDir string) string {
	if topDir != "" {
		return strings.TrimPrefix(name, topDir+"/")
	}
	return name
}

func extractTarGz(r io.Reader, destPath string) error {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	var topDir string
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if parts := strings.SplitN(header.Name, "/", 2); topDir == "" && len(parts) > 1 {
			topDir = parts[0]
		}
		name := stripTopDir(header.Name, topDir)
		if name == "" {
			continue
		}
		target := filepath.Join(destPath, name)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(header.Mode)); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := writeStreamFile(target, os.FileMode(header.Mode), tr); err != nil {
				return err
			}
		}
	}
}

func extractZip(zipPath, destPath string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	var topDir string
	for _, f := range r.File {
		if parts := strings.SplitN(f.Name, "/", 2); len(parts) > 1 && f.FileInfo().IsDir() {
			topDir = parts[0]
			break
		}
	}
	for _, f := range r.File {
		name := stripTopDir(f.Name, topDir)
		if name == "" {
			continue
		}
		target := filepath.Join(destPath, name)
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, f.Mode())
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeStreamFile(target, f.Mode(), rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func writeStreamFile(target string, mode os.FileMode, src io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	f.Close()
	return err
}
