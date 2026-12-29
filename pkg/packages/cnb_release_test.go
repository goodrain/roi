package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseFixture(t *testing.T) (string, map[string]interface{}) {
	t.Helper()
	dir := t.TempDir()
	payload := []byte("archive")
	digest := sha256.Sum256(payload)
	entries := []map[string]string{}
	for _, selector := range [][2]string{{"images", "all"}, {"dependencies", "amd64"}, {"dependencies", "arm64"}} {
		kind, arch := selector[0], selector[1]
		name := "cnb-" + kind + "-" + arch + ".tar.gz"
		if err := os.WriteFile(filepath.Join(dir, name), payload, 0600); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, map[string]string{"name": name, "kind": kind, "architecture": arch, "url": "https://example.invalid/releases/snapshot/" + name, "sha256": hex.EncodeToString(digest[:])})
	}
	return dir, map[string]interface{}{"schema_version": 1, "release": "v6.12.0-release", "images": map[string]string{"builder": "registry.example.invalid/builder:v1@sha256:" + strings.Repeat("a", 64), "run": "registry.example.invalid/run:v1@sha256:" + strings.Repeat("b", 64), "buildkit": "registry.example.invalid/buildkit:v1@sha256:" + strings.Repeat("c", 64)}, "packages": entries}
}
func writeReleaseFixture(t *testing.T, dir string, data map[string]interface{}) {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cnb-release.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	if err := os.WriteFile(filepath.Join(dir, "cnb-release.json.sha256"), []byte(hex.EncodeToString(digest[:])+"  cnb-release.json\n"), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestLoadCNBReleaseSelectsVerifiedArchitecturePackages(t *testing.T) {
	dir, data := releaseFixture(t)
	writeReleaseFixture(t, dir, data)
	release, err := LoadCNBRelease(dir, "v6.12.0-release")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := release.Package("dependencies", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Name != "cnb-dependencies-arm64.tar.gz" {
		t.Fatal(pkg.Name)
	}
	if err := release.VerifyPackage(dir, *pkg); err != nil {
		t.Fatal(err)
	}
	if len(release.Images) != 3 {
		t.Fatalf("optional buildkit lost: %+v", release.Images)
	}
}
func TestLoadCNBReleaseRejectsInvalidMetadata(t *testing.T) {
	for _, field := range []string{"release", "schema", "image", "traversal", "sha", "duplicate", "kind", "architecture", "no-images", "no-dependencies"} {
		t.Run(field, func(t *testing.T) {
			dir, data := releaseFixture(t)
			switch field {
			case "release":
				data["release"] = "v6.11.0-release"
			case "schema":
				data["schema_version"] = 2
			case "image":
				data["images"].(map[string]string)["builder"] = "registry.example.invalid/builder:latest"
			case "traversal":
				data["packages"].([]map[string]string)[0]["name"] = "../escape.tar.gz"
			case "sha":
				data["packages"].([]map[string]string)[0]["sha256"] = ""
			case "kind":
				data["packages"].([]map[string]string)[0]["kind"] = "other"
			case "architecture":
				data["packages"].([]map[string]string)[1]["architecture"] = "riscv64"
			case "no-images":
				data["packages"] = data["packages"].([]map[string]string)[1:]
			case "no-dependencies":
				data["packages"] = data["packages"].([]map[string]string)[:1]
			case "duplicate":
				entries := data["packages"].([]map[string]string)
				data["packages"] = append(entries, entries[0])
			}
			writeReleaseFixture(t, dir, data)
			if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
}
func TestLoadCNBReleaseRejectsTamperedManifestAndPackage(t *testing.T) {
	dir, data := releaseFixture(t)
	writeReleaseFixture(t, dir, data)
	if err := os.WriteFile(filepath.Join(dir, "cnb-release.json.sha256"), []byte(strings.Repeat("0", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err == nil {
		t.Fatal("manifest tamper accepted")
	}
	writeReleaseFixture(t, dir, data)
	release, err := LoadCNBRelease(dir, "v6.12.0-release")
	if err != nil {
		t.Fatal(err)
	}
	pkg, _ := release.Package("images", "all")
	if err := os.WriteFile(filepath.Join(dir, pkg.Name), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := release.VerifyPackage(dir, *pkg); err == nil {
		t.Fatal("package tamper accepted")
	}
}

func TestCNBReleaseDownloadPackagesRequiresOneCompleteIndex(t *testing.T) {
	_, data := releaseFixture(t)
	raw, _ := json.Marshal(data)
	var release CNBRelease
	json.Unmarshal(raw, &release)
	release.Packages[0].Architecture = "amd64"
	if _, err := release.DownloadPackages("all"); err == nil {
		t.Fatal("single-platform images accepted")
	}
	release.Packages = append(release.Packages[:0], CNBReleasePackage{Name: "cnb-images-all.tar.gz", Kind: "images", Architecture: "all", SHA256: strings.Repeat("a", 64), URL: "https://example.invalid/releases/snapshot/images.tar.gz"},
		CNBReleasePackage{Name: "cnb-packages-amd64.tar.gz", Kind: "dependencies", Architecture: "amd64", SHA256: strings.Repeat("b", 64), URL: "https://example.invalid/releases/snapshot/amd64.tar.gz"},
		CNBReleasePackage{Name: "cnb-packages-arm64.tar.gz", Kind: "dependencies", Architecture: "arm64", SHA256: strings.Repeat("c", 64), URL: "https://example.invalid/releases/snapshot/arm64.tar.gz"})
	pkgs, err := release.DownloadPackages("all")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 3 {
		t.Fatalf("packages=%+v", pkgs)
	}
	for _, p := range pkgs {
		if !p.Required || p.SHA256 == "" || p.Version != "v6.12.0-release" {
			t.Fatalf("unverified package %+v", p)
		}
	}
}

func TestCNBReleaseRejectsIncompleteOrNonNativePackages(t *testing.T) {
	for _, field := range []string{"images", "dependencies"} {
		t.Run(field, func(t *testing.T) {
			dir, data := releaseFixture(t)
			entries := data["packages"].([]map[string]string)
			if field == "images" {
				entries[0]["architecture"] = "amd64"
			} else {
				entries[1]["architecture"] = "all"
			}
			writeReleaseFixture(t, dir, data)
			if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err == nil {
				t.Fatal("non-native or incomplete fixed package accepted")
			}
		})
	}
}

func TestCNBReleaseChildReferencesPreserveFrozenTag(t *testing.T) {
	for _, tag := range []string{"latest", "v2"} {
		t.Run(tag, func(t *testing.T) {
			dir, data := releaseFixture(t)
			images := data["images"].(map[string]string)
			data["images_by_arch"] = map[string]map[string]string{"amd64": {
				"builder": strings.Replace(images["builder"], ":v1@", ":"+tag+"@", 1),
				"run":     images["run"],
			}}
			writeReleaseFixture(t, dir, data)
			if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err == nil {
				t.Fatal("child ref drifted from frozen parent tag")
			}
		})
	}
}

func TestCNBReleaseKeepsIndependentImageVersionsAndNativeChildren(t *testing.T) {
	dir, data := releaseFixture(t)
	images := data["images"].(map[string]string)
	images["builder"] = strings.Replace(images["builder"], ":v1@", ":0.0.119@", 1)
	images["run"] = strings.Replace(images["run"], ":v1@", ":0.0.85@", 1)
	childBuilder := strings.Replace(images["builder"], strings.Repeat("a", 64), strings.Repeat("d", 64), 1)
	childRun := strings.Replace(images["run"], strings.Repeat("b", 64), strings.Repeat("e", 64), 1)
	data["images_by_arch"] = map[string]map[string]string{"amd64": {"builder": childBuilder, "run": childRun}}
	writeReleaseFixture(t, dir, data)
	release, err := LoadCNBRelease(dir, "v6.12.0-release")
	if err != nil {
		t.Fatal(err)
	}
	if release.Images["builder"] != images["builder"] || release.Images["run"] != images["run"] {
		t.Fatal("platform version changed the frozen CNB pair")
	}
	if release.ImagesForArch("amd64")["builder"] != childBuilder || release.ImagesForArch("arm64")["run"] != images["run"] {
		t.Fatal("architecture image identities changed")
	}
}

func TestCNBReleaseSnapshotIdentity(t *testing.T) {
	dir, data := releaseFixture(t)
	data["snapshot"] = "0123456789abcdef"
	writeReleaseFixture(t, dir, data)
	release, err := LoadCNBRelease(dir, "v6.12.0-release")
	if err != nil {
		t.Fatal(err)
	}
	if release.Snapshot != "0123456789abcdef" {
		t.Fatal("snapshot identity discarded")
	}
	data["snapshot"] = "unfixed"
	writeReleaseFixture(t, dir, data)
	if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err == nil {
		t.Fatal("invalid snapshot accepted")
	}
}

func TestCNBReleaseFixedPackagesRequireGzipArchives(t *testing.T) {
	for _, index := range []int{0, 1} {
		dir, data := releaseFixture(t)
		pkg := data["packages"].([]map[string]string)[index]
		pkg["name"] = strings.TrimSuffix(pkg["name"], ".tar.gz") + ".tar.zst"
		writeReleaseFixture(t, dir, data)
		if _, err := LoadCNBRelease(dir, "v6.12.0-release"); err == nil {
			t.Fatalf("fixed %s tar.zst package accepted", pkg["kind"])
		}
	}
}

func TestLoadCNBReleaseSupportsFormalOnlineDeliveryWithoutImagesAll(t *testing.T) {
	for _, variant := range []string{"deps-and-mirror", "sdk-binding", "artifacts-mirror", "online-flag-with-deps"} {
		t.Run(variant, func(t *testing.T) {
			dir, data := releaseFixture(t)
			// Remove pre-built images/all package entry.
			depsOnly := data["packages"].([]map[string]string)[1:]
			switch variant {
			case "deps-and-mirror":
				data["packages"] = depsOnly
				data["dependency_mirror"] = "https://buildpack.rainbond.com/cnb/releases/0123456789abcdef/dependencies"
			case "sdk-binding":
				data["packages"] = []map[string]string{}
				data["dependency_mirror"] = "https://buildpack.rainbond.com/cnb/releases/0123456789abcdef/dependencies"
				data["sdk_binding"] = map[string]interface{}{
					"index_url":       "https://buildpack.rainbond.com/cnb/images/sha256/" + strings.Repeat("a", 64) + "/sdk.json",
					"index_sha256":    strings.Repeat("1", 64),
					"manifest_url":    "https://buildpack.rainbond.com/cnb/releases/0123456789abcdef/manifests/" + strings.Repeat("2", 64) + "/cnb-release.json",
					"manifest_sha256": strings.Repeat("2", 64),
					"manifest_size":   1024,
				}
			case "artifacts-mirror":
				data["packages"] = []map[string]string{}
				data["dependency_mirror"] = "https://buildpack.rainbond.com/cnb/releases/0123456789abcdef/dependencies"
				data["artifacts"] = []map[string]interface{}{
					{"path": "dist/runtime.tgz", "sha256": strings.Repeat("3", 64), "architectures": []string{"amd64", "arm64"}},
				}
			case "online-flag-with-deps":
				data["packages"] = depsOnly
				data["online_readiness"] = map[string]interface{}{"offline_archive_required": false}
			}
			writeReleaseFixture(t, dir, data)
			release, err := LoadCNBRelease(dir, "v6.12.0-release")
			if err != nil {
				t.Fatalf("variant %s rejected: %v", variant, err)
			}
			if release.HasImagesArchive() || !release.IsOnlineDelivery() {
				t.Fatalf("variant %s delivery flags wrong: HasImagesArchive=%v IsOnlineDelivery=%v", variant, release.HasImagesArchive(), release.IsOnlineDelivery())
			}

			// Verify ResolveLocalPackage resolves locally packed cnb-images-all.tar.gz with sidecar verification.
			imgPayload := []byte("packed-oci-images")
			imgSum := sha256.Sum256(imgPayload)
			imgHex := hex.EncodeToString(imgSum[:])
			if err := os.WriteFile(filepath.Join(dir, "cnb-images-all.tar.gz"), imgPayload, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "cnb-images-all.tar.gz.sha256"), []byte(imgHex+"  cnb-images-all.tar.gz\n"), 0600); err != nil {
				t.Fatal(err)
			}
			resolved, err := release.ResolveLocalPackage(dir, "images", "all")
			if err != nil {
				t.Fatalf("ResolveLocalPackage images/all failed: %v", err)
			}
			if resolved.Name != "cnb-images-all.tar.gz" || resolved.SHA256 != imgHex {
				t.Fatalf("unexpected resolved images package: %+v", resolved)
			}

			// Tampered sidecar must be rejected.
			if err := os.WriteFile(filepath.Join(dir, "cnb-images-all.tar.gz.sha256"), []byte(strings.Repeat("0", 64)+"  cnb-images-all.tar.gz\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := release.ResolveLocalPackage(dir, "images", "all"); err == nil {
				t.Fatal("tampered local images sidecar accepted")
			}
		})
	}
}

func TestCNBReleaseDownloadPackagesHandlesOnlineDelivery(t *testing.T) {
	_, data := releaseFixture(t)
	data["packages"] = data["packages"].([]map[string]string)[1:]
	data["dependency_mirror"] = "https://buildpack.rainbond.com/cnb/releases/0123456789abcdef/dependencies"
	raw, _ := json.Marshal(data)
	var release CNBRelease
	if err := json.Unmarshal(raw, &release); err != nil {
		t.Fatal(err)
	}
	pkgs, err := release.DownloadPackages("all")
	if err != nil {
		t.Fatalf("online release with dependency tarballs failed DownloadPackages: %v", err)
	}
	if len(pkgs) != 2 || pkgs[0].Arch != "amd64" || pkgs[1].Arch != "arm64" {
		t.Fatalf("unexpected online packages: %+v", pkgs)
	}

	release.Packages = nil
	release.Artifacts = []CNBReleaseArtifact{{Path: "dist/runtime.tgz", SHA256: strings.Repeat("3", 64), Architectures: []string{"amd64"}}}
	if _, err := release.DownloadPackages("amd64"); err == nil || !strings.Contains(err.Error(), "download-cnb-release.py") {
		t.Fatalf("expected actionable error for artifact-only online release, got: %v", err)
	}
}

func TestCNBReleaseValidatesImageChildren(t *testing.T) {
	dir, data := releaseFixture(t)
	data["packages"] = []map[string]string{}
	data["dependency_mirror"] = "https://buildpack.rainbond.com/cnb/releases/0123456789abcdef/dependencies"
	data["artifacts"] = []map[string]interface{}{
		{"path": "@yarnpkg/cli-dist/-/cli-dist-4.18.1.tgz", "sha256": strings.Repeat("3", 64), "architectures": []string{"amd64", "arm64"}},
	}
	data["image_children"] = map[string]map[string]string{
		"builder": {"amd64": "sha256:" + strings.Repeat("1", 64), "arm64": "sha256:" + strings.Repeat("2", 64)},
		"run":     {"amd64": "sha256:" + strings.Repeat("3", 64), "arm64": "sha256:" + strings.Repeat("4", 64)},
	}
	writeReleaseFixture(t, dir, data)
	release, err := LoadCNBRelease(dir, "v6.12.0-release")
	if err != nil {
		t.Fatalf("valid image_children rejected: %v", err)
	}
	if release.ImageChildren["builder"]["amd64"] != "sha256:"+strings.Repeat("1", 64) {
		t.Fatalf("unexpected parsed image_children: %+v", release.ImageChildren)
	}

	for name, bad := range map[string]map[string]map[string]string{
		"unknown-role": {"unknown": {"amd64": "sha256:" + strings.Repeat("1", 64)}},
		"empty-role":   {"builder": {}},
		"bad-arch":     {"builder": {"ppc64le": "sha256:" + strings.Repeat("1", 64)}},
		"bad-digest":   {"builder": {"amd64": "invalid"}},
	} {
		t.Run(name, func(t *testing.T) {
			d, fixture := releaseFixture(t)
			fixture["image_children"] = bad
			writeReleaseFixture(t, d, fixture)
			if _, err := LoadCNBRelease(d, "v6.12.0-release"); err == nil {
				t.Fatalf("invalid image_children %s accepted", name)
			}
		})
	}
}

func TestLoadCNBReleaseAllowsPatchReleaseReuseWithinSameMinor(t *testing.T) {
	dir, data := releaseFixture(t)
	data["release"] = "v6.13.0-release"
	writeReleaseFixture(t, dir, data)

	// Patch release v6.13.1-release may reuse frozen v6.13.0-release CNB manifest.
	rel, err := LoadCNBRelease(dir, "v6.13.1-release")
	if err != nil {
		t.Fatalf("expected patch release reuse to succeed: %v", err)
	}
	if rel.Release != "v6.13.0-release" {
		t.Fatalf("unexpected release: %s", rel.Release)
	}

	// Cross-minor reuse must remain rejected.
	if _, err := LoadCNBRelease(dir, "v6.14.0-release"); err == nil {
		t.Fatal("cross-minor CNB release reuse accepted")
	}

	// Newer patch manifest for an older requested patch must be rejected.
	data["release"] = "v6.13.2-release"
	writeReleaseFixture(t, dir, data)
	if _, err := LoadCNBRelease(dir, "v6.13.1-release"); err == nil {
		t.Fatal("future patch CNB manifest accepted for older release")
	}
}
