package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCNBDescriptorEightMiBBoundary(t *testing.T) {
	base := `{"schema_version":1,"release":"v0.0.0-release","images":{"builder":"docker.io/example/builder:test@sha256:` + strings.Repeat("1", 64) + `","run":"docker.io/example/run:test@sha256:` + strings.Repeat("2", 64) + `"},"packages":[{"name":"images.tar.gz","kind":"images","architecture":"all","sha256":"` + strings.Repeat("4", 64) + `","url":"https://public.example/images.tar.gz"},{"name":"fixture.tar.gz","kind":"dependencies","architecture":"amd64","sha256":"` + strings.Repeat("3", 64) + `","url":"https://public.example/fixture.tar.gz"}]}`
	for _, n := range []int{4*1024*1024 + 1, 8 * 1024 * 1024, 8*1024*1024 + 1} {
		dir := t.TempDir()
		body := []byte(base + strings.Repeat(" ", n-len(base)))
		sum := sha256.Sum256(body)
		if err := os.WriteFile(filepath.Join(dir, "cnb-release.json"), body, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cnb-release.json.sha256"), []byte(hex.EncodeToString(sum[:])+"  cnb-release.json\n"), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadCNBRelease(dir, "v0.0.0-release")
		if n <= 8*1024*1024 && err != nil {
			t.Fatalf("size %d rejected: %v", n, err)
		}
		if n > 8*1024*1024 && err == nil {
			t.Fatalf("oversized descriptor accepted: %d", n)
		}
	}
}

func TestFetchCNBDescriptorEightMiBBoundary(t *testing.T) {
	_, fixture := releaseFixture(t)
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{4*1024*1024 + 1, 8 * 1024 * 1024, 8*1024*1024 + 1} {
		body := string(raw) + strings.Repeat(" ", size-len(raw))
		sum := sha256.Sum256([]byte(body))
		client := &http.Client{Transport: releaseRoundTripper(func(r *http.Request) (*http.Response, error) {
			content := body
			if strings.HasSuffix(r.URL.Path, ".sha256") {
				content = hex.EncodeToString(sum[:]) + "  cnb-release.json\n"
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(content)), Request: r}, nil
		})}
		release, err := fetchCNBRelease(client, "https://example.invalid/releases/download/v6.12.0-release", "v6.12.0-release")
		if size > 8*1024*1024 {
			if err == nil {
				t.Fatalf("oversized remote descriptor accepted: %d", size)
			}
			continue
		}
		if err != nil {
			t.Fatalf("remote descriptor size %d rejected: %v", size, err)
		}
		dir := t.TempDir()
		if err := release.Save(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err != nil {
			t.Fatalf("downloaded descriptor could not be loaded: %v", err)
		}
	}
}
