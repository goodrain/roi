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

func TestGetCNBImagesAMD64(t *testing.T) {
	t.Parallel()

	gotImages := GetCNBImages("amd64")
	wantImages := []string{
		"registry.cn-hangzhou.aliyuncs.com/goodrain/buildkit:v0.12.0",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98",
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
		"registry.cn-hangzhou.aliyuncs.com/goodrain/buildkit:v0.12.0",
		"registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98",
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
		"goodrain.me/ubuntu-noble-builder:0.0.98",
		"goodrain.me/ubuntu-noble-run:0.0.73",
		"goodrain.me/builder-jammy-full:0.3.613",
		"goodrain.me/run-jammy-full:0.1.141",
	}
	var gotTargets []string
	for _, mapping := range got {
		gotTargets = append(gotTargets, mapping.TargetImage)
	}
	if !reflect.DeepEqual(gotTargets, wantTargets) {
		t.Fatalf("GetCNBImageMappings() targets = %v, want %v", gotTargets, wantTargets)
	}
}

func TestGetCNBImageMappingsARM64(t *testing.T) {
	t.Parallel()

	got := GetCNBImageMappings("arm64")
	if len(got) != 2 {
		t.Fatalf("len(GetCNBImageMappings()) = %d, want 2", len(got))
	}

	wantTargets := []string{
		"goodrain.me/ubuntu-noble-builder:0.0.98",
		"goodrain.me/ubuntu-noble-run:0.0.73",
	}
	var gotTargets []string
	for _, mapping := range got {
		gotTargets = append(gotTargets, mapping.TargetImage)
	}
	if !reflect.DeepEqual(gotTargets, wantTargets) {
		t.Fatalf("GetCNBImageMappings() targets = %v, want %v", gotTargets, wantTargets)
	}
}
