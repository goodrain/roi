package sourcebuild

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

func dependencyInventoryFixture() (*packages.CNBRelease, map[string]interface{}, map[string][]byte) {
	images := map[string]string{
		"builder": "registry.example.invalid/cnb/ubuntu-noble-builder:0.1.1@sha256:" + strings.Repeat("a", 64),
		"run":     "registry.example.invalid/cnb/ubuntu-noble-run:0.1.0@sha256:" + strings.Repeat("b", 64),
	}
	release := &packages.CNBRelease{Release: "v6.13.0-release", Snapshot: strings.Repeat("a", 16), Images: images}
	body := []byte("actual selected runtime bytes")
	sum := sha256.Sum256(body)
	manifest := map[string]interface{}{
		"schema_version": 1,
		"release":        release.Release,
		"snapshot":       release.Snapshot,
		"images":         images,
		"artifacts": []interface{}{map[string]interface{}{
			"path": "dist/runtime.tgz", "sha256": hex.EncodeToString(sum[:]),
			"architectures": []interface{}{"amd64"},
		}},
		"buildpacks": []interface{}{map[string]interface{}{"arch": "amd64", "id": "example/runtime", "version": "1.0.0"}},
	}
	return release, manifest, map[string][]byte{"dist/runtime.tgz": body}
}

func writeDependencyInventory(t *testing.T, manifest map[string]interface{}, files map[string][]byte, extra []tar.Header) string {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tw := tar.NewWriter(gz)
	add := func(name string, body []byte) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		add(name, body)
	}
	if manifest != nil {
		body, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		add("manifest.json", body)
	}
	for i := range extra {
		if err := tw.WriteHeader(&extra[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "dependencies.tar.gz")
	if err := os.WriteFile(name, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestCNBDependencyInventoryMatchesFixedImagesArchitectureAndEveryResource(t *testing.T) {
	for _, scenario := range []string{"valid", "valid-arm64", "snapshot-mismatch", "other-platform-release", "other-builder", "other-run", "missing-images", "wrong-schema", "missing-artifact", "extra-artifact", "corrupt-artifact", "wrong-artifact-architecture", "ambiguous-architecture", "wrong-buildpack-architecture", "empty-artifacts", "duplicate-artifact", "bad-artifact-sha", "unsafe-artifact-path", "missing-manifest", "duplicate-file", "duplicate-manifest", "symlink", "traversal", "unsupported-architecture", "nil-release"} {
		t.Run(scenario, func(t *testing.T) {
			release, manifest, files := dependencyInventoryFixture()
			arch := "amd64"
			artifacts := manifest["artifacts"].([]interface{})
			artifact := artifacts[0].(map[string]interface{})
			var extra []tar.Header
			switch scenario {
			case "valid-arm64":
				arch = "arm64"
				artifact["architectures"] = []interface{}{arch}
				manifest["buildpacks"] = []interface{}{map[string]interface{}{"arch": arch}}
			case "snapshot-mismatch":
				manifest["snapshot"] = strings.Repeat("b", 16)
			case "other-platform-release":
				manifest["release"] = "v6.12.0-release"
			case "other-builder", "other-run":
				images := map[string]string{}
				for role, ref := range release.Images {
					images[role] = ref
				}
				images[strings.TrimPrefix(scenario, "other-")] += "different"
				manifest["images"] = images
			case "missing-images":
				delete(manifest, "images")
			case "wrong-schema":
				manifest["schema_version"] = 2
			case "missing-artifact":
				delete(files, "dist/runtime.tgz")
			case "extra-artifact":
				files["extra.tgz"] = []byte("untracked")
			case "corrupt-artifact":
				files["dist/runtime.tgz"] = []byte("other bytes")
			case "wrong-artifact-architecture":
				artifact["architectures"] = []interface{}{"arm64"}
			case "ambiguous-architecture":
				artifact["architectures"] = []interface{}{"amd64", "arm64"}
			case "wrong-buildpack-architecture":
				manifest["buildpacks"] = []interface{}{map[string]interface{}{"arch": "arm64"}}
			case "empty-artifacts":
				manifest["artifacts"] = []interface{}{}
			case "duplicate-artifact":
				manifest["artifacts"] = []interface{}{artifact, artifact}
			case "bad-artifact-sha":
				artifact["sha256"] = "unknown"
			case "unsafe-artifact-path":
				artifact["path"] = "../runtime.tgz"
			case "missing-manifest":
				manifest = nil
			case "duplicate-file":
				extra = []tar.Header{{Name: "dist/runtime.tgz", Typeflag: tar.TypeReg}}
			case "duplicate-manifest":
				extra = []tar.Header{{Name: "manifest.json", Typeflag: tar.TypeReg}}
			case "symlink":
				extra = []tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "dist/runtime.tgz"}}
			case "traversal":
				extra = []tar.Header{{Name: "../escape", Typeflag: tar.TypeReg}}
			case "unsupported-architecture":
				arch = "ppc64le"
			case "nil-release":
				release = nil
			}
			archive := writeDependencyInventory(t, manifest, files, extra)
			err := validateCNBDependencyInventory(archive, release, arch)
			if (err == nil) != (scenario == "valid" || scenario == "valid-arm64" || scenario == "other-platform-release") {
				t.Fatalf("scenario %s: %v", scenario, err)
			}
		})
	}
}

func TestCNBDependencyInventoryRejectsBrokenGzipAndOversizedMetadata(t *testing.T) {
	release, manifest, files := dependencyInventoryFixture()
	name := writeDependencyInventory(t, manifest, files, nil)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-5] ^= 1
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateCNBDependencyInventory(name, release, "amd64"); err == nil {
		t.Fatal("accepted broken gzip checksum")
	}

	manifest["padding"] = strings.Repeat("x", 8*1024*1024)
	name = writeDependencyInventory(t, manifest, files, nil)
	if err := validateCNBDependencyInventory(name, release, "amd64"); err == nil {
		t.Fatal("accepted oversized manifest")
	}
}

func TestCNBDependencyInventoryRetainsOriginalBytesAcrossFormalImageAliases(t *testing.T) {
	for _, mode := range []string{"same-digests", "builder-drift", "run-drift", "source-not-pinned", "source-invalid-digest", "source-empty-name"} {
		t.Run(mode, func(t *testing.T) {
			release, manifest, files := dependencyInventoryFixture()
			original := map[string]string{}
			for role, ref := range release.Images {
				original[role] = ref
			}
			manifest["images"] = original
			// SDK source names and producer release stay immutable. A newer
			// platform descriptor selects formal aliases of those same roots.
			release.Release = "v6.14.0-release"
			release.Images = map[string]string{
				"builder": "mirror.example.invalid/formal/ubuntu-noble-builder:0.2.0@sha256:" + strings.Repeat("a", 64),
				"run":     "mirror.example.invalid/formal/ubuntu-noble-run:0.2.1@sha256:" + strings.Repeat("b", 64),
			}
			switch mode {
			case "builder-drift":
				release.Images["builder"] = strings.ReplaceAll(release.Images["builder"], strings.Repeat("a", 64), strings.Repeat("c", 64))
			case "run-drift":
				release.Images["run"] = strings.ReplaceAll(release.Images["run"], strings.Repeat("b", 64), strings.Repeat("c", 64))
			case "source-not-pinned":
				original["builder"] = "registry.example.invalid/cnb/builder:candidate"
			case "source-invalid-digest":
				original["run"] = "registry.example.invalid/cnb/run:candidate@sha256:not-a-sha"
			case "source-empty-name":
				original["builder"] = "@sha256:" + strings.Repeat("a", 64)
			}
			archive := writeDependencyInventory(t, manifest, files, nil)
			err := validateCNBDependencyInventory(archive, release, "amd64")
			if (err == nil) != (mode == "same-digests") {
				t.Fatalf("mode %s: %v", mode, err)
			}
		})
	}
}

func TestCNBDependencyInventorySharedNoblePHPAliases(t *testing.T) {
	for _, mode := range []string{"explicit-php-aliases", "shared-noble-omitted-php-roles", "php-builder-drift-when-omitted", "php-run-drift-when-explicit"} {
		t.Run(mode, func(t *testing.T) {
			release, manifest, files := dependencyInventoryFixture()
			builderDigest := strings.Repeat("a", 64)
			runDigest := strings.Repeat("b", 64)
			original := map[string]string{
				"builder": "registry.example.invalid/cnb/ubuntu-noble-builder:0.0.238@sha256:" + builderDigest,
				"run":     "registry.example.invalid/cnb/ubuntu-noble-run:0.0.238@sha256:" + runDigest,
			}
			release.Images = map[string]string{
				"builder":     "mirror.example.invalid/formal/ubuntu-noble-builder:0.0.238@sha256:" + builderDigest,
				"run":         "mirror.example.invalid/formal/ubuntu-noble-run:0.0.238@sha256:" + runDigest,
				"php_builder": "mirror.example.invalid/formal/ubuntu-noble-builder:0.0.238@sha256:" + builderDigest,
				"php_run":     "mirror.example.invalid/formal/ubuntu-noble-run:0.0.238@sha256:" + runDigest,
			}
			switch mode {
			case "explicit-php-aliases":
				original["php_builder"] = "registry.example.invalid/cnb/ubuntu-noble-php-builder:0.0.238@sha256:" + builderDigest
				original["php_run"] = "registry.example.invalid/cnb/ubuntu-noble-php-run:0.0.238@sha256:" + runDigest
			case "shared-noble-omitted-php-roles":
				// manifest only lists physical builder/run; release maps php_* to same digests.
			case "php-builder-drift-when-omitted":
				release.Images["php_builder"] = "mirror.example.invalid/formal/ubuntu-noble-php-builder:0.0.238@sha256:" + strings.Repeat("d", 64)
			case "php-run-drift-when-explicit":
				original["php_builder"] = original["builder"]
				original["php_run"] = "registry.example.invalid/cnb/ubuntu-noble-php-run:0.0.238@sha256:" + strings.Repeat("e", 64)
			}
			manifest["images"] = original
			archive := writeDependencyInventory(t, manifest, files, nil)
			err := validateCNBDependencyInventory(archive, release, "amd64")
			wantOK := mode == "explicit-php-aliases" || mode == "shared-noble-omitted-php-roles"
			if (err == nil) != wantOK {
				t.Fatalf("mode %s: %v", mode, err)
			}
		})
	}
}
