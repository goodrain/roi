package packages

import (
	"reflect"
	"sort"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func TestAnalyzeComponentsSourcebuildIncludesOnlyCNBPackages(t *testing.T) {
	t.Parallel()

	analyzer := NewAnalyzer(&v1alpha1.Cluster{})
	analyzer.SetArch("amd64")

	manifest, err := analyzer.AnalyzeComponents([]string{"sourcebuild"})
	if err != nil {
		t.Fatalf("AnalyzeComponents() error = %v", err)
	}

	var got []string
	for _, pkg := range manifest.GetPackagesByComponent("sourcebuild") {
		got = append(got, pkg.Name)
	}
	sort.Strings(got)

	want := []string{
		"cnb-images-amd64.tar.zst",
		"cnb-packages-amd64.tar.zst",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sourcebuild package names = %v, want %v", got, want)
	}
}

func TestAnalyzeComponentsSourcebuildArchAllIncludesMultiArchImagesAndNativeDependencies(t *testing.T) {
	t.Parallel()

	analyzer := NewAnalyzer(&v1alpha1.Cluster{})
	analyzer.SetArch("all")

	manifest, err := analyzer.AnalyzeComponents([]string{"sourcebuild"})
	if err != nil {
		t.Fatalf("AnalyzeComponents() error = %v", err)
	}

	got := make(map[string]string)
	for _, pkg := range manifest.GetPackagesByComponent("sourcebuild") {
		if _, exists := got[pkg.Name]; exists {
			t.Fatalf("duplicate sourcebuild package %q", pkg.Name)
		}
		got[pkg.Name] = pkg.Arch
	}

	want := map[string]string{
		"cnb-images-multiarch.tar.zst": "all",
		"cnb-packages-amd64.tar.zst":   "amd64",
		"cnb-packages-arm64.tar.zst":   "arm64",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sourcebuild packages = %v, want %v", got, want)
	}
	for _, unwanted := range []string{
		"cnb-images-amd64.tar.zst",
		"cnb-images-arm64.tar.zst",
		"cnb-packages-all.tar.zst",
	} {
		if _, exists := got[unwanted]; exists {
			t.Fatalf("sourcebuild packages unexpectedly include %q", unwanted)
		}
	}
}

func TestAnalyzeArchAllProducesCompleteDeDuplicatedManifest(t *testing.T) {
	t.Parallel()

	cluster := v1alpha1.GenerateSingleNodeConfig("127.0.0.1", "root", "node1")
	cluster.ApplyDefaults()
	cluster.Storage.NFS.Enabled = true
	cluster.Storage.NFS.StorageClass.Enabled = true
	cluster.Database.MySQL.Enabled = true

	analyzer := NewAnalyzer(cluster)
	analyzer.SetArch("all")
	manifest, err := analyzer.Analyze()
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	wantArch := map[string]string{
		"install.sh":                                 "all",
		"rke2.linux-amd64.tar.gz":                    "amd64",
		"sha256sum-amd64.txt":                        "amd64",
		"rke2.linux-arm64.tar.gz":                    "arm64",
		"sha256sum-arm64.txt":                        "arm64",
		"rke2-images-multiarch.tar.zst":              "all",
		"rke2-images-calico-multiarch.tar.zst":       "all",
		"rke2-runtime-bootstrap-amd64.tar.zst":       "amd64",
		"rke2-runtime-bootstrap-arm64.tar.zst":       "arm64",
		"rainbond-images-multiarch.tar.zst":          "all",
		"cnb-images-multiarch.tar.zst":               "all",
		"cnb-packages-amd64.tar.zst":                 "amd64",
		"cnb-packages-arm64.tar.zst":                 "arm64",
		"rainbond.tgz":                               "all",
		"nfs-subdir-external-provisioner-4.0.18.tgz": "all",
		"mysql-14.0.3.tgz":                           "all",
	}
	got := make(map[string]string, len(manifest.Packages))
	for _, pkg := range manifest.Packages {
		if _, exists := got[pkg.Name]; exists {
			t.Fatalf("duplicate package %q in all-architecture manifest", pkg.Name)
		}
		got[pkg.Name] = pkg.Arch
	}
	if !reflect.DeepEqual(got, wantArch) {
		t.Fatalf("all-architecture manifest = %v, want %v", got, wantArch)
	}

	for _, checksum := range []string{"sha256sum-amd64.txt", "sha256sum-arm64.txt"} {
		pkg := manifest.GetPackage("rke2", checksum)
		if pkg == nil || !pkg.Required {
			t.Fatalf("%s must be required in all-architecture manifest: %#v", checksum, pkg)
		}
	}
}

func TestAnalyzeArchAllRejectsUnsupportedDownloadArchitecture(t *testing.T) {
	t.Parallel()

	analyzer := NewAnalyzer(&v1alpha1.Cluster{})
	analyzer.SetArch("s390x")

	if _, err := analyzer.Analyze(); err == nil {
		t.Fatal("Analyze() error = nil, want unsupported architecture error")
	}
}

func TestGetCNBImagesAMD64(t *testing.T) {
	t.Parallel()

	gotImages := GetCNBImages("amd64")
	wantImages := []string{
		"registry.cn-hangzhou.aliyuncs.com/goodrain/buildkit:v0.35.1-rainbond.1",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-run:0.0.73",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/builder-jammy-full:0.3.613",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/run-jammy-full:0.1.141",
	}
	if !reflect.DeepEqual(gotImages, wantImages) {
		t.Fatalf("GetCNBImages() = %v, want %v", gotImages, wantImages)
	}
}

func TestGetCNBImagesARM64(t *testing.T) {
	t.Parallel()

	gotImages := GetCNBImages("arm64")
	wantImages := []string{
		"registry.cn-hangzhou.aliyuncs.com/goodrain/buildkit:v0.35.1-rainbond.1",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-run:0.0.73",
	}
	if !reflect.DeepEqual(gotImages, wantImages) {
		t.Fatalf("GetCNBImages() = %v, want %v", gotImages, wantImages)
	}
}

func TestGetCNBImageMappingsAMD64(t *testing.T) {
	t.Parallel()

	got := GetCNBImageMappings("amd64")
	if len(got) != 4 {
		t.Fatalf("len(GetCNBImageMappings()) = %d, want 4", len(got))
	}

	wantTargets := []string{
		"goodrain.me/ubuntu-noble-builder:0.0.98-security.1",
		"goodrain.me/ubuntu-noble-run:0.0.73",
		"goodrain.me/builder-jammy-full:0.3.613",
		"goodrain.me/run-jammy-full:0.1.141",
	}
	var gotTargets []string
	var gotPushTargets []string
	for _, mapping := range got {
		gotTargets = append(gotTargets, mapping.TargetImage)
		if mapping.PushToRegistry {
			gotPushTargets = append(gotPushTargets, mapping.TargetImage)
		}
	}
	if !reflect.DeepEqual(gotTargets, wantTargets) {
		t.Fatalf("GetCNBImageMappings() targets = %v, want %v", gotTargets, wantTargets)
	}
	wantPushTargets := []string{
		"goodrain.me/ubuntu-noble-run:0.0.73",
		"goodrain.me/run-jammy-full:0.1.141",
	}
	if !reflect.DeepEqual(gotPushTargets, wantPushTargets) {
		t.Fatalf("GetCNBImageMappings() push targets = %v, want %v", gotPushTargets, wantPushTargets)
	}
}

func TestGetCNBImageMappingsARM64(t *testing.T) {
	t.Parallel()

	got := GetCNBImageMappings("arm64")
	if len(got) != 2 {
		t.Fatalf("len(GetCNBImageMappings()) = %d, want 2", len(got))
	}

	wantTargets := []string{
		"goodrain.me/ubuntu-noble-builder:0.0.98-security.1",
		"goodrain.me/ubuntu-noble-run:0.0.73",
	}
	var gotTargets []string
	var gotPushTargets []string
	for _, mapping := range got {
		gotTargets = append(gotTargets, mapping.TargetImage)
		if mapping.PushToRegistry {
			gotPushTargets = append(gotPushTargets, mapping.TargetImage)
		}
	}
	if !reflect.DeepEqual(gotTargets, wantTargets) {
		t.Fatalf("GetCNBImageMappings() targets = %v, want %v", gotTargets, wantTargets)
	}
	wantPushTargets := []string{"goodrain.me/ubuntu-noble-run:0.0.73"}
	if !reflect.DeepEqual(gotPushTargets, wantPushTargets) {
		t.Fatalf("GetCNBImageMappings() push targets = %v, want %v", gotPushTargets, wantPushTargets)
	}
}
