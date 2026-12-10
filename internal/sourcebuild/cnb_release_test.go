package sourcebuild

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestVerifyCNBDependencyArchiveRejectsTraversalAndLinks(t *testing.T) {
	for _, kind := range []string{"safe", "traversal", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			var data bytes.Buffer
			gz := gzip.NewWriter(&data)
			archive := tar.NewWriter(gz)
			name := "dist/runtime.tgz"
			typ := byte(tar.TypeReg)
			if kind == "traversal" {
				name = "../escape"
			}
			if kind == "symlink" {
				typ = tar.TypeSymlink
			}
			header := &tar.Header{Name: name, Typeflag: typ, Mode: 0600, Linkname: "/etc/passwd"}
			if err := archive.WriteHeader(header); err != nil {
				t.Fatal(err)
			}
			archive.Close()
			gz.Close()
			path := filepath.Join(t.TempDir(), "deps.tar.gz")
			os.WriteFile(path, data.Bytes(), 0600)
			err := verifyCNBDependencyArchive(path)
			if (err == nil) != (kind == "safe") {
				t.Fatalf("kind %s error %v", kind, err)
			}
		})
	}
}

func TestReleaseAssetResolutionRequiresAllPlatformArchive(t *testing.T) {
	service, _, _ := newTestService(t)
	service.cnbRelease = &packages.CNBRelease{Packages: []packages.CNBReleasePackage{
		{Name: "images.tar.gz", Kind: "images", Architecture: "amd64"},
	}}
	if err := service.resolveReleaseAssets(); err == nil || !strings.Contains(err.Error(), "all-platform") {
		t.Fatalf("missing full index accepted: %v", err)
	}
}

func TestReleaseTransferVerifiesRemoteSHA256BeforeExtraction(t *testing.T) {
	service, nodes, manager := newTestService(t)
	data := []byte("archive")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	path := filepath.Join(t.TempDir(), "test.tar.gz")
	os.WriteFile(path, data, 0600)
	conn := manager.connections[nodes[0].Name]
	remote := "/tmp/roi-cnb-" + hash + ".tar.gz"
	command := "sha256sum " + shellQuote(remote) + " 2>/dev/null | cut -d ' ' -f1"
	conn.results[command] = commandResult{stdout: strings.Repeat("0", 64)}
	_, err := service.transferReleaseArchive(nodes[0], path, hash)
	if err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("remote corruption accepted: %v", err)
	}
	if len(conn.uploads) != 1 {
		t.Fatalf("uploads=%v", conn.uploads)
	}
}

func TestReleaseReferencesUseIndexAndKeepFixedTag(t *testing.T) {
	service, _, _ := newTestService(t)
	index := "registry.example.invalid/cnb/ubuntu-noble-run:security.2@sha256:" + strings.Repeat("a", 64)
	service.cnbRelease = &packages.CNBRelease{Images: map[string]string{"run": index}, ImagesByArch: map[string]map[string]string{"amd64": {"run": "registry.example.invalid/cnb/ubuntu-noble-run:security.2@sha256:" + strings.Repeat("b", 64)}}}
	refs := service.releaseImageReferences()
	if len(refs) != 1 || refs[0].Digest != "sha256:"+strings.Repeat("a", 64) || refs[0].Source != "registry.example.invalid/cnb/ubuntu-noble-run:security.2" || !refs[0].PushToRegistry {
		t.Fatalf("references=%+v", refs)
	}
}

func TestFixedCNBReleaseInstallsBothArchitecturesAndRetainsIndex(t *testing.T) {
	logger.InitForTest()
	for _, broken := range []string{"none", "imported-index", "registry-index", "registry-fetch", "api-restart"} {
		t.Run(broken, func(t *testing.T) {
			service, nodes, manager := newMultiArchTestService(t, true)
			service.config.Cluster.Registry.External.Enabled = true
			service.config.Cluster.Registry.External.Domain = "registry.example.invalid"
			service.config.Cluster.Registry.External.Username = "test-user"
			service.config.Cluster.Registry.External.Scheme = "http"
			service.cnbReleaseDir = t.TempDir()
			service.chaosNodeArch = map[string]string{"chaos-amd": "amd64", "chaos-arm": "arm64"}
			service.chaosNodesByArch = map[string][]*v1alpha1.HostConfig{"amd64": {nodes[0]}, "arm64": {nodes[1]}}
			service.checker = readyAPIChecker(t)
			apiClient := service.checker.clientset.(*fake.Clientset)
			restarts := 0
			apiClient.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
				restarts++
				for _, node := range nodes {
					if !containsCommandSubstring(manager.connections[node.Name].commands, "BP_DEPENDENCY_MIRROR.new") {
						t.Fatal("API restarted before all node dependencies were activated")
					}
				}
				first := manager.connections[nodes[0].Name].commands
				for _, ref := range service.releaseImageReferences() {
					if ref.PushToRegistry && !containsCommandSubstring(first, releaseRegistryFetchCommand(ref, service.cnbRegistryTarget())) {
						t.Fatal("API restarted before pair registry verification")
					}
				}
				if broken == "api-restart" {
					return true, nil, fmt.Errorf("API restart rejected")
				}
				return false, nil, nil
			})
			oci := newImageArchiveFixture(t, "none")
			image := oci.archive(t)
			imgSum := sha256.Sum256(image)
			imgHash := hex.EncodeToString(imgSum[:])
			release := &packages.CNBRelease{ManifestSHA256: strings.Repeat("a", 64), Release: "v6.12.0-release", Images: oci.images, Packages: []packages.CNBReleasePackage{
				{Name: "cnb-images-all.tar.gz", Kind: "images", Architecture: "all", SHA256: imgHash},
			}}
			service.cnbRelease = release
			if err := os.WriteFile(filepath.Join(service.cnbReleaseDir, "cnb-images-all.tar.gz"), image, 0600); err != nil {
				t.Fatal(err)
			}
			for _, arch := range []string{"amd64", "arm64"} {
				_, manifest, files := dependencyInventoryFixture()
				manifest["release"] = release.Release
				manifest["images"] = release.Images
				manifest["artifacts"].([]interface{})[0].(map[string]interface{})["architectures"] = []interface{}{arch}
				manifest["buildpacks"] = []interface{}{map[string]interface{}{"arch": arch}}
				dependencyPath := writeDependencyInventory(t, manifest, files, nil)
				payload, err := os.ReadFile(dependencyPath)
				if err != nil {
					t.Fatal(err)
				}
				depSum := sha256.Sum256(payload)
				p := packages.CNBReleasePackage{Name: "cnb-packages-" + arch + ".tar.gz", Kind: "dependencies", Architecture: arch, SHA256: hex.EncodeToString(depSum[:])}
				release.Packages = append(release.Packages, p)
				if err := os.WriteFile(filepath.Join(service.cnbReleaseDir, p.Name), payload, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, node := range nodes {
				conn := manager.connections[node.Name]
				dependency, err := release.Package("dependencies", service.chaosNodeArch[node.Name])
				if err != nil {
					t.Fatal(err)
				}
				for _, hash := range []string{dependency.SHA256, imgHash} {
					cmd := "sha256sum " + shellQuote("/tmp/roi-cnb-"+hash+".tar.gz") + " 2>/dev/null | cut -d ' ' -f1"
					conn.results[cmd] = commandResult{stdout: hash}
				}
				for _, ref := range service.releaseImageReferences() {
					cmd := releaseCTR + " images ls " + shellQuote("name=="+ref.Source) + " | awk 'NR == 2 {print $3}'"
					digest := ref.Digest
					if broken == "imported-index" && node.Name == "chaos-arm" {
						digest = "sha256:" + strings.Repeat("0", 64)
					}
					conn.results[cmd] = commandResult{stdout: digest}
				}
			}
			for _, ref := range service.releaseImageReferences() {
				cmd := releaseCTR + " images ls " + shellQuote("name=="+ref.Target) + " | awk 'NR == 2 {print $3}'"
				digest := ref.Digest
				if broken == "registry-index" {
					digest = "sha256:" + strings.Repeat("0", 64)
				}
				manager.connections[nodes[0].Name].results[cmd] = commandResult{stdout: digest}
				if broken == "registry-fetch" {
					manager.connections[nodes[0].Name].results[releaseRegistryFetchCommand(ref, service.cnbRegistryTarget())] = commandResult{err: fmt.Errorf("registry authorization failed")}
				}
			}
			if err := service.resolveReleaseAssets(); err != nil {
				t.Fatal(err)
			}
			err := service.installCNBRelease(nodes)
			if broken != "none" {
				if broken == "api-restart" {
					if err == nil || restarts != 1 {
						t.Fatalf("API failure falsely succeeded: restarts=%d error=%v", restarts, err)
					}
					return
				}
				if restarts != 0 {
					t.Fatal("failed resources restarted API")
				}
				if err == nil {
					t.Fatal("bad index digest accepted")
				}
				for _, conn := range manager.connections {
					if containsCommandSubstring(conn.commands, "BP_DEPENDENCY_MIRROR.new") {
						t.Fatal("failed install activated dependency mirror")
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if restarts != 1 {
				t.Fatalf("successful preparation API restarts=%d", restarts)
			}
			for _, node := range nodes {
				commands := manager.connections[node.Name].commands
				if !containsCommandSubstring(commands, "images import --all-platforms --no-unpack -") {
					t.Fatal("missing all-platform image import")
				}
				for _, ref := range service.releaseImageReferences() {
					if !containsCommandSubstring(commands, "images tag --force "+shellQuote(ref.Source)+" "+shellQuote(ref.Target+"@"+ref.Digest)) {
						t.Fatal("missing digest-pinned offline image alias")
					}
				}
				if node.Name == nodes[0].Name && !containsCommandSubstring(commands, "content fetch --all-platforms ") {
					t.Fatal("registry verification bypassed authenticated remote resolver")
				}
				if !containsCommandSubstring(commands, "BP_DEPENDENCY_MIRROR.new") {
					t.Fatal("dependency mirror was not activated")
				}
				if !containsCommandSubstring(commands, "releases/"+release.ManifestSHA256+"/"+service.chaosNodeArch[node.Name]) {
					t.Fatal("wrong dependency architecture activated")
				}
				for _, cmd := range commands {
					if strings.Contains(cmd, "images push ") && (strings.Contains(cmd, "--platform") || strings.Contains(cmd, "--all-platforms")) {
						t.Fatal("push uses unsupported or platform-restricting option")
					}
				}
			}
		})
	}
}

func TestReleaseExtractionRunsAndCleansStaging(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	payload := []byte("verified dependency")
	if err := tw.WriteHeader(&tar.Header{Name: "dist/runtime.tgz", Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	tw.Write(payload)
	tw.Close()
	gz.Close()
	root := t.TempDir()
	input := filepath.Join(root, "archive '$ literal.tar.gz")
	target := filepath.Join(root, "release", "amd64")
	if err := os.WriteFile(input, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive.Bytes())
	hash := hex.EncodeToString(sum[:])
	command := buildReleaseExtractionCommand(input, target, hash)
	if output, err := exec.Command("bash", "-o", "pipefail", "-c", command).CombinedOutput(); err != nil {
		t.Fatalf("actual extraction failed: %v\n%s", err, output)
	}
	got, err := os.ReadFile(filepath.Join(target, "dist/runtime.tgz"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("bad extracted bytes: %v", err)
	}
	staged, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".roi-cnb-stage.*"))
	if len(staged) != 0 {
		t.Fatalf("staging directories leaked: %v", staged)
	}
	if output, err := exec.Command("bash", "-o", "pipefail", "-c", command).CombinedOutput(); err != nil {
		t.Fatalf("idempotent extraction failed: %v\n%s", err, output)
	}
}

func TestReleaseExtractionFailureRemovesPrivateStaging(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "broken.tar.gz")
	target := filepath.Join(root, "release", "amd64")
	if err := os.WriteFile(input, []byte("broken gzip"), 0600); err != nil {
		t.Fatal(err)
	}
	command := buildReleaseExtractionCommand(input, target, strings.Repeat("a", 64))
	if output, err := exec.Command("bash", "-o", "pipefail", "-c", command).CombinedOutput(); err == nil {
		t.Fatalf("corrupted gzip unexpectedly succeeded: %s", output)
	}
	staged, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".roi-cnb-stage.*"))
	if len(staged) != 0 {
		t.Fatalf("failed extraction leaked directories: %v", staged)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("failed extraction exposed final dependency directory")
	}
}
