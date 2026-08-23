package packages

import (
	"fmt"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

func TestGetRKE2PackagesIncludesCalicoImagesForEveryDownloadArchitecture(t *testing.T) {
	t.Parallel()

	tests := []struct {
		arch string
		name string
	}{
		{arch: "amd64", name: "rke2-images-calico.linux-amd64.tar.zst"},
		{arch: "arm64", name: "rke2-images-calico.linux-arm64.tar.zst"},
		{arch: "all", name: "rke2-images-calico-multiarch.tar.zst"},
	}

	for _, tt := range tests {
		t.Run(tt.arch, func(t *testing.T) {
			t.Parallel()

			pkgs := GetRKE2Packages(version.DefaultRKE2Version, tt.arch)
			pkg := findPackageByName(pkgs, tt.name)
			if pkg == nil {
				t.Fatalf("GetRKE2Packages(%q) did not include %q", tt.arch, tt.name)
			}
			wantURL := fmt.Sprintf(
				"https://pkg.rainbond.com/rke2/releases/download/%s/%s",
				version.DefaultRKE2Version,
				tt.name,
			)
			if len(pkg.URLs) != 1 || pkg.URLs[0] != wantURL {
				t.Fatalf("%s URLs = %v, want [%s]", tt.name, pkg.URLs, wantURL)
			}
			if pkg.Required {
				t.Fatalf("%s is globally required; it should become required only for Calico CNI", tt.name)
			}
		})
	}
}

func TestAnalyzerMarksCalicoImageRequiredOnlyForCalicoCNI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		cni      string
		required bool
	}{
		{name: "canal", cni: "canal"},
		{name: "calico", cni: "calico", required: true},
		{name: "multus with calico", cni: "multus,calico", required: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cluster := &v1alpha1.Cluster{}
			cluster.ApplyDefaults()
			cluster.Kubernetes.CNI = tt.cni
			analyzer := NewAnalyzer(cluster)
			analyzer.SetArch("amd64")

			manifest, err := analyzer.AnalyzeComponents([]string{"rke2"})
			if err != nil {
				t.Fatalf("AnalyzeComponents() error = %v", err)
			}
			pkg := manifest.GetPackage("rke2", "rke2-images-calico.linux-amd64.tar.zst")
			if pkg == nil {
				t.Fatal("Calico image package missing from RKE2 download manifest")
			}
			if pkg.Required != tt.required {
				t.Fatalf("Calico package Required = %t, want %t for CNI %q", pkg.Required, tt.required, tt.cni)
			}
		})
	}
}
