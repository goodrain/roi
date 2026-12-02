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

type releaseRoundTripper func(*http.Request) (*http.Response, error)

func (f releaseRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestFetchCNBReleaseVerifiesChecksumAndSavesOriginal(t *testing.T) {
	_, data := releaseFixture(t)
	raw, _ := json.Marshal(data)
	sum := sha256.Sum256(raw)
	client := &http.Client{Transport: releaseRoundTripper(func(r *http.Request) (*http.Response, error) {
		body := string(raw)
		if strings.HasSuffix(r.URL.Path, ".sha256") {
			body = hex.EncodeToString(sum[:]) + "  cnb-release.json\n"
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	release, err := fetchCNBRelease(client, "https://example.invalid/releases/download/v6.12.0-release", "v6.12.0-release")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := release.Save(dir); err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(filepath.Join(dir, "cnb-release.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(installed) != string(raw) {
		t.Fatal("original manifest bytes changed")
	}
	if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err != nil {
		t.Fatal(err)
	}
}
func TestFetchCNBReleaseRejectsMissingOrCorruptedAttachments(t *testing.T) {
	for _, kind := range []string{"missing", "corrupt", "wrong-checksum-name"} {
		t.Run(kind, func(t *testing.T) {
			client := &http.Client{Transport: releaseRoundTripper(func(r *http.Request) (*http.Response, error) {
				status := 200
				body := "{}"
				if kind == "missing" {
					status = 404
				}
				if strings.HasSuffix(r.URL.Path, ".sha256") {
					body = strings.Repeat("a", 64) + "  cnb-release.json"
					if kind == "wrong-checksum-name" {
						body = strings.Repeat("a", 64) + "  another.json"
					}
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			if _, err := fetchCNBRelease(client, "https://example.invalid/releases/download/v6.12.0-release", "v6.12.0-release"); err == nil {
				t.Fatal("bad attachment accepted")
			}
		})
	}
}
