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

func TestFetchNamedCNBReleaseSupportsVersionedMirrorAndPatchReuse(t *testing.T) {
	_, data := releaseFixture(t)
	data["release"] = "v6.13.0-release"
	raw, _ := json.Marshal(data)
	sum := sha256.Sum256(raw)
	hexSum := hex.EncodeToString(sum[:])

	client := &http.Client{Transport: releaseRoundTripper(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/roi/cnb-release-6.13.1.json.sha256":
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(hexSum + "  cnb-release-6.13.1.json\n")), Request: r}, nil
		case "/roi/cnb-release-6.13.1.json":
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw))), Request: r}, nil
		default:
			return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("not found")), Request: r}, nil
		}
	})}

	rel, err := fetchNamedCNBRelease(client, "https://pkg.rainbond.com/roi", "cnb-release-6.13.1.json", "v6.13.1-release")
	if err != nil {
		t.Fatalf("fetchNamedCNBRelease failed: %v", err)
	}
	if rel.Release != "v6.13.0-release" || rel.ManifestSHA256 != hexSum {
		t.Fatalf("unexpected release: %+v", rel)
	}
}

func TestResolvePrebuiltPackagesForOnlineDelivery(t *testing.T) {
	imgSHA := strings.Repeat("1", 64)
	amdSHA := strings.Repeat("2", 64)
	armSHA := strings.Repeat("3", 64)
	rel := &CNBRelease{
		SchemaVersion:    1,
		Release:          "v6.13.0-release",
		DependencyMirror: "https://buildpack.rainbond.com/cnb/releases/f5fc32295a2b8a89/dependencies",
		Artifacts:        []CNBReleaseArtifact{{Path: "ftp/python/3.14.11/Python-3.14.11.tgz", SHA256: strings.Repeat("4", 64), Architectures: []string{"amd64", "arm64"}}},
	}

	client := &http.Client{Transport: releaseRoundTripper(func(r *http.Request) (*http.Response, error) {
		files := map[string]string{
			"/roi/cnb-images-6.13.1-all.tar.gz.sha256":      imgSHA + "  cnb-images-6.13.1-all.tar.gz\n",
			"/roi/cnb-packages-6.13.1-amd64.tar.gz.sha256":  amdSHA + "  cnb-packages-6.13.1-amd64.tar.gz\n",
			"/roi/cnb-packages-6.13.1-arm64.tar.gz.sha256":  armSHA + "  cnb-packages-6.13.1-arm64.tar.gz\n",
		}
		if body, ok := files[r.URL.Path]; ok {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("missing")), Request: r}, nil
	})}

	pkgs, err := rel.resolvePrebuiltPackages(client, "https://pkg.rainbond.com/roi", "v6.13.1-release", "all")
	if err != nil {
		t.Fatalf("resolvePrebuiltPackages failed: %v", err)
	}
	if len(pkgs) != 3 {
		t.Fatalf("expected 3 packages, got %d: %+v", len(pkgs), pkgs)
	}
	if pkgs[0].LocalPath != "cnb-images-all.tar.gz" || pkgs[0].SHA256 != imgSHA || pkgs[0].URLs[0] != "https://pkg.rainbond.com/roi/cnb-images-6.13.1-all.tar.gz" {
		t.Fatalf("unexpected images package: %+v", pkgs[0])
	}
	if pkgs[1].LocalPath != "cnb-packages-amd64.tar.gz" || pkgs[1].SHA256 != amdSHA || pkgs[1].URLs[0] != "https://pkg.rainbond.com/roi/cnb-packages-6.13.1-amd64.tar.gz" {
		t.Fatalf("unexpected amd64 package: %+v", pkgs[1])
	}
	if pkgs[2].LocalPath != "cnb-packages-arm64.tar.gz" || pkgs[2].SHA256 != armSHA || pkgs[2].URLs[0] != "https://pkg.rainbond.com/roi/cnb-packages-6.13.1-arm64.tar.gz" {
		t.Fatalf("unexpected arm64 package: %+v", pkgs[2])
	}
}
