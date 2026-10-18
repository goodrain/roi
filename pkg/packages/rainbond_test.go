package packages

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"testing"
)

func TestGetRainbondPackagesNormalizesChartVersionInURL(t *testing.T) {
	pkgs := GetRainbondPackages(version.RainbondVersion, "amd64")

	var chartPkg *Package
	for i := range pkgs {
		if pkgs[i].Name == "rainbond.tgz" {
			chartPkg = &pkgs[i]
			break
		}
	}

	if chartPkg == nil {
		t.Fatal("rainbond chart package not found")
	}

	want := "https://chart.rainbond.com/charts/rainbond-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + ".tgz"
	if len(chartPkg.URLs) != 1 || chartPkg.URLs[0] != want {
		t.Fatalf("chart URL = %v, want [%s]", chartPkg.URLs, want)
	}
}

func TestGetRainbondPackagesArchAllUsesVersionedMultiArchRemoteName(t *testing.T) {
	pkgs := GetRainbondPackages(version.RainbondVersion, "all")

	pkg := findPackageByName(pkgs, "rainbond-images-multiarch.tar.zst")
	if pkg == nil {
		t.Fatal("multiarch Rainbond image package not found")
	}
	if pkg.Arch != "all" {
		t.Fatalf("multiarch Rainbond image package arch = %q, want all", pkg.Arch)
	}
	wantURL := "https://pkg.rainbond.com/roi/rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-multiarch.tar.zst"
	if len(pkg.URLs) != 1 || pkg.URLs[0] != wantURL {
		t.Fatalf("multiarch Rainbond image URL = %v, want [%s]", pkg.URLs, wantURL)
	}
	if pkg.LocalPath != "rainbond-images-multiarch.tar.zst" {
		t.Fatalf("multiarch Rainbond local path = %q", pkg.LocalPath)
	}
}

func findPackageByName(pkgs []Package, name string) *Package {
	for i := range pkgs {
		if pkgs[i].Name == name {
			return &pkgs[i]
		}
	}
	return nil
}
