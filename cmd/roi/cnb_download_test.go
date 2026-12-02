package roi

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

func TestCNBDownloadDoesNotSilentlyFallBackToLegacy(t *testing.T) {
	manifest := &packages.PackageManifest{Packages: packages.GetCNBPackages("amd64")}
	_, err := resolveDownloadCNB(manifest, "v6.12.0-release", "amd64", t.TempDir(), false, func(string) (*packages.CNBRelease, error) { return nil, fmt.Errorf("missing fixed release manifest") })
	if err == nil || !strings.Contains(err.Error(), "no legacy fallback") {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestCNBDownloadLegacyModeIsExplicitAndRejectsMixedDirectory(t *testing.T) {
	logger.InitForTest()
	manifest := &packages.PackageManifest{Packages: packages.GetCNBPackages("amd64")}
	fetch := func(string) (*packages.CNBRelease, error) {
		t.Fatal("legacy mode unexpectedly fetched current manifest")
		return nil, nil
	}
	dir := t.TempDir()
	if _, err := resolveDownloadCNB(manifest, "v6.4.0-release", "amd64", dir, true, fetch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cnb-release.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveDownloadCNB(manifest, "v6.4.0-release", "amd64", dir, true, fetch); err == nil {
		t.Fatal("mixed legacy/fixed directory accepted")
	}
}

func TestCNBDownloadUsesFixedImageArchiveAndNativeDependencies(t *testing.T) {
	manifest := &packages.PackageManifest{Packages: append([]packages.Package{{Name: "platform.tar.zst", Component: "rainbond"}}, packages.GetCNBPackages("amd64")...)}
	release := &packages.CNBRelease{Release: "v6.12.0-release", Packages: []packages.CNBReleasePackage{
		{Name: "cnb-images-all.tar.gz", Kind: "images", Architecture: "all", SHA256: strings.Repeat("a", 64), URL: "https://example.invalid/snapshot/images.tar.gz"},
		{Name: "cnb-packages-amd64.tar.gz", Kind: "dependencies", Architecture: "amd64", SHA256: strings.Repeat("b", 64), URL: "https://example.invalid/snapshot/amd64.tar.gz"},
	}}
	got, err := resolveDownloadCNB(manifest, release.Release, "amd64", t.TempDir(), false, func(request string) (*packages.CNBRelease, error) {
		if request != release.Release {
			t.Fatal("wrong requested release")
		}
		return release, nil
	})
	if err != nil || got != release {
		t.Fatalf("unexpected resolution %v", err)
	}
	if len(manifest.Packages) != 3 || manifest.Packages[1].Arch != "all" || manifest.Packages[2].Arch != "amd64" {
		t.Fatalf("wrong package selection %+v", manifest.Packages)
	}
}
