package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxCNBReleaseManifestSize = 8 * 1024 * 1024

var cnbReleasePattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+-release$`)
var cnbSnapshotPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
var cnbSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var cnbImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+:[A-Za-z0-9_][A-Za-z0-9_.-]*@sha256:[0-9a-f]{64}$`)
var cnbPackageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)

// CNBRelease is the immutable release manifest shipped next to offline packages.
// Its checksum protects integrity; publisher authenticity depends on the trusted
// source used to acquire the manifest (or an externally pinned checksum).
type CNBRelease struct {
	SchemaVersion  int                          `json:"schema_version"`
	Release        string                       `json:"release"`
	Snapshot       string                       `json:"snapshot,omitempty"`
	Images         map[string]string            `json:"images"`
	ImagesByArch   map[string]map[string]string `json:"images_by_arch,omitempty"`
	Packages       []CNBReleasePackage          `json:"packages"`
	rawManifest    []byte
	ManifestSHA256 string `json:"-"`
}

type CNBReleasePackage struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	SHA256       string `json:"sha256"`
	Architecture string `json:"architecture"`
	Kind         string `json:"kind"`
}

// LoadCNBRelease never silently falls back when present metadata is invalid.
func LoadCNBRelease(dir, expectedRelease string) (*CNBRelease, error) {
	path := filepath.Join(dir, "cnb-release.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) > maxCNBReleaseManifestSize {
		return nil, fmt.Errorf("CNB release manifest is too large")
	}
	checksum, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return nil, fmt.Errorf("CNB release checksum: %w", err)
	}
	parts := strings.Fields(string(checksum))
	if len(parts) < 1 || len(parts) > 2 || !cnbSHA256Pattern.MatchString(parts[0]) || (len(parts) == 2 && strings.TrimPrefix(parts[1], "*") != "cnb-release.json") {
		return nil, fmt.Errorf("invalid CNB release checksum")
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != parts[0] {
		return nil, fmt.Errorf("CNB release manifest SHA256 mismatch")
	}
	var release CNBRelease
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, fmt.Errorf("parse CNB release: %w", err)
	}
	release.ManifestSHA256 = parts[0]
	release.rawManifest = data
	if err := release.Validate(expectedRelease); err != nil {
		return nil, err
	}
	return &release, nil
}

func (r *CNBRelease) Validate(expectedRelease string) error {
	if r.SchemaVersion != 1 || !cnbReleasePattern.MatchString(r.Release) || r.Release != expectedRelease {
		return fmt.Errorf("CNB release does not match expected schema/release %s", expectedRelease)
	}
	if r.Snapshot != "" && !cnbSnapshotPattern.MatchString(r.Snapshot) {
		return fmt.Errorf("invalid CNB release snapshot identity")
	}
	if r.Images["builder"] == "" || r.Images["run"] == "" {
		return fmt.Errorf("CNB release requires builder and run images")
	}
	if (r.Images["php_builder"] == "") != (r.Images["php_run"] == "") {
		return fmt.Errorf("CNB PHP builder/run must be paired")
	}
	for role, ref := range r.Images {
		switch role {
		case "builder", "run", "php_builder", "php_run", "buildkit":
		default:
			return fmt.Errorf("unknown CNB image role %q", role)
		}
		if !cnbImagePattern.MatchString(ref) {
			return fmt.Errorf("invalid digest-pinned CNB image %s", role)
		}
		tag := strings.Split(ref, "@")[0]
		tag = tag[strings.LastIndex(tag, ":")+1:]
		if tag == "latest" || tag == "main" || tag == "master" {
			return fmt.Errorf("mutable CNB image tag is not allowed")
		}
	}
	for arch, images := range r.ImagesByArch {
		if arch != "amd64" && arch != "arm64" {
			return fmt.Errorf("unsupported CNB image architecture")
		}
		if images["builder"] == "" || images["run"] == "" {
			return fmt.Errorf("CNB architecture requires builder/run images")
		}
		for role, ref := range images {
			if parent, ok := r.Images[role]; !ok || !cnbImagePattern.MatchString(ref) || strings.SplitN(ref, "@", 2)[0] != strings.SplitN(parent, "@", 2)[0] {
				return fmt.Errorf("CNB architecture image %s must preserve the frozen repository and tag", role)
			}
		}
	}
	names, selectors := map[string]bool{}, map[string]bool{}
	for _, p := range r.Packages {
		if !cnbPackageNamePattern.MatchString(p.Name) || strings.Contains(p.Name, "..") || !strings.HasSuffix(p.Name, ".tar.gz") {
			return fmt.Errorf("unsafe CNB package filename")
		}
		if names[p.Name] {
			return fmt.Errorf("duplicate CNB package filename")
		}
		names[p.Name] = true
		if p.Kind != "images" && p.Kind != "dependencies" {
			return fmt.Errorf("unsupported CNB package kind")
		}
		if p.Architecture != "amd64" && p.Architecture != "arm64" && p.Architecture != "all" {
			return fmt.Errorf("unsupported CNB package architecture")
		}
		if (p.Kind == "images" && p.Architecture != "all") || (p.Kind == "dependencies" && p.Architecture == "all") {
			return fmt.Errorf("CNB release requires complete image indices and architecture-specific dependencies")
		}
		selector := p.Kind + "/" + p.Architecture
		if selectors[selector] {
			return fmt.Errorf("duplicate CNB package kind/architecture")
		}
		selectors[selector] = true
		if !cnbSHA256Pattern.MatchString(p.SHA256) {
			return fmt.Errorf("CNB package requires SHA256")
		}
		if err := validateCNBDownloadURL(p.URL); err != nil {
			return err
		}
	}
	if !selectors["images/all"] || (!selectors["dependencies/amd64"] && !selectors["dependencies/arm64"]) {
		return fmt.Errorf("CNB release requires complete image indices and native dependency packages")
	}
	return nil
}

func (r *CNBRelease) Package(kind, arch string) (*CNBReleasePackage, error) {
	var found *CNBReleasePackage
	for i := range r.Packages {
		p := &r.Packages[i]
		if p.Kind == kind && (p.Architecture == arch || p.Architecture == "all") {
			if found != nil {
				return nil, fmt.Errorf("ambiguous CNB %s package for %s", kind, arch)
			}
			found = p
		}
	}
	if found == nil {
		return nil, fmt.Errorf("CNB %s package for %s is absent from fixed release", kind, arch)
	}
	return found, nil
}

func (r *CNBRelease) VerifyPackage(dir string, p CNBReleasePackage) error {
	path := filepath.Join(dir, p.Name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("CNB package is not a regular file")
	}
	return (&Package{SHA256: p.SHA256}).VerifyFile(path)
}

// ImagesForArch uses child-manifest digests when supplied by the release.
func (r *CNBRelease) ImagesForArch(arch string) map[string]string {
	if images := r.ImagesByArch[arch]; len(images) > 0 {
		return images
	}
	return r.Images
}
