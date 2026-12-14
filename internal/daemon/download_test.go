package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyGitHubAssetRedirects(t *testing.T) {
	for url, allowed := range map[string]bool{
		"https://release-assets.githubusercontent.com/asset":              true,
		"https://objects.githubusercontent.com/asset":                     true,
		"http://release-assets.githubusercontent.com/asset":               false,
		"https://release-assets.githubusercontent.com.example.test/asset": false,
		"https://example.test@release-assets.githubusercontent.com/asset": false,
	} {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if (checkAssetRedirect(req, nil) == nil) != allowed {
			t.Errorf("unexpected decision for %s", url)
		}
	}
}

func TestInstallCloudflaredAsset(t *testing.T) {
	content := []byte("fixture executable, not run")
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "cloudflared", Typeflag: tar.TypeReg, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string][]byte{"binary": content, "archive.tgz": tgz.Bytes()} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "cloudflared")
			asset := releaseAsset{Name: name, Size: int64(len(body)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(body))}
			for _, invalid := range [][]byte{body[:len(body)-1], make([]byte, len(body)), append(bytes.Clone(body), 0)} {
				if err := installAsset(bytes.NewReader(invalid), dest, asset); err == nil {
					t.Fatal("accepted an unverified binary")
				}
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
					t.Fatal("failed download left a partial file")
				}
			}
			if err := installAsset(bytes.NewReader(body), dest, asset); err != nil {
				t.Fatal(err)
			}
			if _, err := checkCloudflaredPath(dest); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, content) {
				t.Fatal("installed binary differs")
			}
		})
	}
}
