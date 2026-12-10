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
