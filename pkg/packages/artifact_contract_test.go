package packages

import (
	"fmt"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"reflect"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

type packageContract struct {
	component string
	arch      string
	required  bool
	url       string
	localPath string
}

func TestAnalyzeArchAllArtifactContracts(t *testing.T) {
	t.Parallel()

	manifest := analyzeArtifactContractManifest(t, "all")
	want := map[string]packageContract{
		"install.sh": {
			component: "rke2",
			arch:      "all",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/rke2-install.sh",
			localPath: "install.sh",
		},
		"rke2.linux-amd64.tar.gz": {
			component: "rke2",
			arch:      "amd64",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2.linux-amd64.tar.gz",
			localPath: "rke2.linux-amd64.tar.gz",
		},
		"sha256sum-amd64.txt": {
			component: "rke2",
			arch:      "amd64",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/sha256sum-amd64.txt",
			localPath: "sha256sum-amd64.txt",
		},
		"rke2.linux-arm64.tar.gz": {
			component: "rke2",
			arch:      "arm64",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2.linux-arm64.tar.gz",
			localPath: "rke2.linux-arm64.tar.gz",
		},
		"sha256sum-arm64.txt": {
			component: "rke2",
			arch:      "arm64",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/sha256sum-arm64.txt",
			localPath: "sha256sum-arm64.txt",
		},
		"rke2-images-multiarch.tar.zst": {
			component: "rke2",
			arch:      "all",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2-images-multiarch.tar.zst",
			localPath: "rke2-images-multiarch.tar.zst",
		},
		"rke2-images-calico-multiarch.tar.zst": {
			component: "rke2",
			arch:      "all",
			required:  false,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2-images-calico-multiarch.tar.zst",
			localPath: "rke2-images-calico-multiarch.tar.zst",
		},
		"rke2-runtime-bootstrap-amd64.tar.zst": {
			component: "rke2",
			arch:      "amd64",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2-runtime-bootstrap-amd64.tar.zst",
			localPath: "rke2-runtime-bootstrap-amd64.tar.zst",
		},
		"rke2-runtime-bootstrap-arm64.tar.zst": {
			component: "rke2",
			arch:      "arm64",
			required:  true,
			url:       "https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2-runtime-bootstrap-arm64.tar.zst",
			localPath: "rke2-runtime-bootstrap-arm64.tar.zst",
		},
		"rainbond.tgz": {
			component: "rainbond",
			arch:      "all",
			required:  true,
			url:       "https://chart.rainbond.com/charts/rainbond-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + ".tgz",
			localPath: "rainbond.tgz",
		},
		"rainbond-images-multiarch.tar.zst": {
			component: "rainbond",
			arch:      "all",
			required:  true,
			url:       "https://pkg.rainbond.com/roi/rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-multiarch.tar.zst",
			localPath: "rainbond-images-multiarch.tar.zst",
		},
		"cnb-packages-amd64.tar.zst": {
			component: "sourcebuild",
			arch:      "amd64",
			required:  false,
			url:       "https://pkg.rainbond.com/roi/cnb-packages-amd64.tar.zst",
			localPath: "cnb-packages-amd64.tar.zst",
		},
		"cnb-packages-arm64.tar.zst": {
			component: "sourcebuild",
			arch:      "arm64",
			required:  false,
			url:       "https://pkg.rainbond.com/roi/cnb-packages-arm64.tar.zst",
			localPath: "cnb-packages-arm64.tar.zst",
		},
		"cnb-images-multiarch.tar.zst": {
			component: "sourcebuild",
			arch:      "all",
			required:  false,
			url:       "https://pkg.rainbond.com/roi/cnb-images-multiarch.tar.zst",
			localPath: "cnb-images-multiarch.tar.zst",
		},
	}

	assertPackageContracts(t, manifest.Packages, want)
}

func TestAnalyzeNativeArchitectureArtifactContracts(t *testing.T) {
	t.Parallel()

	for _, arch := range []string{"amd64", "arm64"} {
		arch := arch
		t.Run(arch, func(t *testing.T) {
			t.Parallel()

			manifest := analyzeArtifactContractManifest(t, arch)
			want := map[string]packageContract{
				"install.sh": {
					component: "rke2",
					arch:      "all",
					required:  true,
					url:       "https://pkg.rainbond.com/rke2/rke2-install.sh",
					localPath: "install.sh",
				},
				fmt.Sprintf("rke2.linux-%s.tar.gz", arch): {
					component: "rke2",
					arch:      arch,
					required:  true,
					url:       fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2.linux-%s.tar.gz", arch),
					localPath: fmt.Sprintf("rke2.linux-%s.tar.gz", arch),
				},
				fmt.Sprintf("rke2-images.linux-%s.tar.zst", arch): {
					component: "rke2",
					arch:      arch,
					required:  true,
					url:       fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2-images.linux-%s.tar.zst", arch),
					localPath: fmt.Sprintf("rke2-images.linux-%s.tar.zst", arch),
				},
				fmt.Sprintf("rke2-images-calico.linux-%s.tar.zst", arch): {
					component: "rke2",
					arch:      arch,
					required:  false,
					url:       fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/rke2-images-calico.linux-%s.tar.zst", arch),
					localPath: fmt.Sprintf("rke2-images-calico.linux-%s.tar.zst", arch),
				},
				fmt.Sprintf("sha256sum-%s.txt", arch): {
					component: "rke2",
					arch:      arch,
					required:  false,
					url:       fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/v1.30.4+rke2r1/sha256sum-%s.txt", arch),
					localPath: fmt.Sprintf("sha256sum-%s.txt", arch),
				},
				"rainbond.tgz": {
					component: "rainbond",
					arch:      "all",
					required:  true,
					url:       "https://chart.rainbond.com/charts/rainbond-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + ".tgz",
					localPath: "rainbond.tgz",
				},
				fmt.Sprintf("rainbond-images-%s.tar.zst", arch): {
					component: "rainbond",
					arch:      arch,
					required:  true,
					url:       fmt.Sprintf("https://pkg.rainbond.com/roi/rainbond-images-%s-%s.tar.zst", version.NormalizeRainbondArtifactVersion(version.RainbondVersion), arch),
					localPath: fmt.Sprintf("rainbond-images-%s.tar.zst", arch),
				},
				fmt.Sprintf("cnb-packages-%s.tar.zst", arch): {
					component: "sourcebuild",
					arch:      arch,
					required:  false,
					url:       fmt.Sprintf("https://pkg.rainbond.com/roi/cnb-packages-%s.tar.zst", arch),
					localPath: fmt.Sprintf("cnb-packages-%s.tar.zst", arch),
				},
				fmt.Sprintf("cnb-images-%s.tar.zst", arch): {
					component: "sourcebuild",
					arch:      arch,
					required:  false,
					url:       fmt.Sprintf("https://pkg.rainbond.com/roi/cnb-images-%s.tar.zst", arch),
					localPath: fmt.Sprintf("cnb-images-%s.tar.zst", arch),
				},
			}

			assertPackageContracts(t, manifest.Packages, want)
		})
	}
}

func analyzeArtifactContractManifest(t *testing.T, arch string) *PackageManifest {
	t.Helper()

	cluster := &v1alpha1.Cluster{}
	cluster.Kubernetes.Version = "v1.30.4+rke2r1"
	cluster.Rainbond.Version = version.RainbondVersion
	analyzer := NewAnalyzer(cluster)
	analyzer.SetArch(arch)

	manifest, err := analyzer.Analyze()
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}
	return manifest
}

func assertPackageContracts(t *testing.T, got []Package, want map[string]packageContract) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("package count = %d, want %d: %#v", len(got), len(want), got)
	}

	seen := make(map[string]struct{}, len(got))
	for _, pkg := range got {
		if _, exists := seen[pkg.Name]; exists {
			t.Fatalf("duplicate package %q", pkg.Name)
		}
		seen[pkg.Name] = struct{}{}

		contract, exists := want[pkg.Name]
		if !exists {
			t.Fatalf("unexpected package %q", pkg.Name)
		}
		if pkg.Component != contract.component {
			t.Errorf("%s component = %q, want %q", pkg.Name, pkg.Component, contract.component)
		}
		if pkg.Arch != contract.arch {
			t.Errorf("%s arch = %q, want %q", pkg.Name, pkg.Arch, contract.arch)
		}
		if pkg.Required != contract.required {
			t.Errorf("%s required = %v, want %v", pkg.Name, pkg.Required, contract.required)
		}
		if !reflect.DeepEqual(pkg.URLs, []string{contract.url}) {
			t.Errorf("%s URLs = %v, want [%s]", pkg.Name, pkg.URLs, contract.url)
		}
		if pkg.LocalPath != contract.localPath {
			t.Errorf("%s local path = %q, want %q", pkg.Name, pkg.LocalPath, contract.localPath)
		}
	}
}
