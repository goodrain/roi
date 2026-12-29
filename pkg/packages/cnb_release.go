package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const maxCNBReleaseManifestSize = 8 * 1024 * 1024

var cnbReleasePattern = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)-release$`)
var cnbSnapshotPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
var cnbSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var cnbDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var cnbImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+:[A-Za-z0-9_][A-Za-z0-9_.-]*@sha256:[0-9a-f]{64}$`)
var cnbPackageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)

// CNBSDKBinding links a formal online release manifest to its immutable TOS sdk.json index.
type CNBSDKBinding struct {
	IndexURL       string `json:"index_url"`
	IndexSHA256    string `json:"index_sha256"`
	ManifestURL    string `json:"manifest_url"`
	ManifestSHA256 string `json:"manifest_sha256"`
	ManifestSize   int64  `json:"manifest_size"`
}

// CNBReleaseArtifact describes one immutable runtime SDK artifact on the TOS dependency mirror.
type CNBReleaseArtifact struct {
	Path          string   `json:"path"`
	SHA256        string   `json:"sha256"`
	Architectures []string `json:"architectures"`
}

// CNBOnlineReadiness records online delivery flags from formal Rainbond CNB preparation.
type CNBOnlineReadiness struct {
	OfflineArchiveRequired *bool `json:"offline_archive_required,omitempty"`
}

// CNBRelease is the immutable release manifest shipped next to offline packages.
// Its checksum protects integrity; publisher authenticity depends on the trusted
// source used to acquire the manifest (or an externally pinned checksum).
type CNBRelease struct {
	SchemaVersion    int                          `json:"schema_version"`
	Release          string                       `json:"release"`
	Snapshot         string                       `json:"snapshot,omitempty"`
	Images           map[string]string            `json:"images"`
	ImagesByArch     map[string]map[string]string `json:"images_by_arch,omitempty"`
	ImageChildren    map[string]map[string]string `json:"image_children,omitempty"`
	Packages         []CNBReleasePackage          `json:"packages"`
	DependencyMirror string                       `json:"dependency_mirror,omitempty"`
	SDKBinding       *CNBSDKBinding               `json:"sdk_binding,omitempty"`
	Artifacts        []CNBReleaseArtifact         `json:"artifacts,omitempty"`
	OnlineReadiness  *CNBOnlineReadiness          `json:"online_readiness,omitempty"`
	rawManifest      []byte
	ManifestSHA256   string `json:"-"`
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

func parseCNBReleaseVersion(release string) (int, int, int, bool) {
	matches := cnbReleasePattern.FindStringSubmatch(release)
	if len(matches) != 4 {
		return 0, 0, 0, false
	}
	major, err1 := strconv.Atoi(matches[1])
	minor, err2 := strconv.Atoi(matches[2])
	patch, err3 := strconv.Atoi(matches[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return major, minor, patch, true
}

// isCompatibleCNBRelease allows patch releases (e.g. v6.13.1-release) to reuse
// an earlier patch's frozen CNB manifest within the same major.minor series.
func isCompatibleCNBRelease(manifestRelease, expectedRelease string) bool {
	mMaj, mMin, mPatch, ok1 := parseCNBReleaseVersion(manifestRelease)
	eMaj, eMin, ePatch, ok2 := parseCNBReleaseVersion(expectedRelease)
	if !ok1 || !ok2 {
		return false
	}
	return mMaj == eMaj && mMin == eMin && mPatch <= ePatch
}

func (r *CNBRelease) Validate(expectedRelease string) error {
	if r.SchemaVersion != 1 || !isCompatibleCNBRelease(r.Release, expectedRelease) {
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
	for role, children := range r.ImageChildren {
		if _, ok := r.Images[role]; !ok {
			return fmt.Errorf("unknown CNB image_children role %q", role)
		}
		if len(children) == 0 {
			return fmt.Errorf("CNB image_children for %s must not be empty", role)
		}
		for arch, digest := range children {
			if arch != "amd64" && arch != "arm64" {
				return fmt.Errorf("unsupported CNB image_children architecture")
			}
			if !cnbDigestPattern.MatchString(digest) {
				return fmt.Errorf("invalid CNB image_children digest for %s/%s", role, arch)
			}
		}
	}
	if r.DependencyMirror != "" {
		if err := validateCNBDownloadURL(r.DependencyMirror); err != nil {
			return fmt.Errorf("CNB dependency_mirror: %w", err)
		}
	}
	if r.SDKBinding != nil {
		if err := validateCNBDownloadURL(r.SDKBinding.IndexURL); err != nil {
			return fmt.Errorf("CNB sdk_binding index_url: %w", err)
		}
		if !cnbSHA256Pattern.MatchString(r.SDKBinding.IndexSHA256) {
			return fmt.Errorf("CNB sdk_binding requires valid index_sha256")
		}
		if err := validateCNBDownloadURL(r.SDKBinding.ManifestURL); err != nil {
			return fmt.Errorf("CNB sdk_binding manifest_url: %w", err)
		}
		if !cnbSHA256Pattern.MatchString(r.SDKBinding.ManifestSHA256) || r.SDKBinding.ManifestSize <= 0 {
			return fmt.Errorf("CNB sdk_binding requires valid manifest_sha256 and positive manifest_size")
		}
	}
	seenArtifacts := map[string]bool{}
	for _, a := range r.Artifacts {
		clean := path.Clean(a.Path)
		if a.Path == "" || clean != a.Path || clean == "." || clean == ".." || path.IsAbs(clean) || strings.HasPrefix(clean, "../") || strings.Contains(a.Path, "\\") || clean == "manifest.json" || seenArtifacts[clean] {
			return fmt.Errorf("unsafe or duplicate CNB artifact path")
		}
		seenArtifacts[clean] = true
		if !cnbSHA256Pattern.MatchString(a.SHA256) {
			return fmt.Errorf("CNB artifact requires SHA256")
		}
		if len(a.Architectures) == 0 {
			return fmt.Errorf("CNB artifact requires architectures")
		}
		seenArch := map[string]bool{}
		for _, arch := range a.Architectures {
			if (arch != "amd64" && arch != "arm64") || seenArch[arch] {
				return fmt.Errorf("invalid CNB artifact architecture")
			}
			seenArch[arch] = true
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
	hasImagesArchive := selectors["images/all"]
	hasDepPackages := selectors["dependencies/amd64"] || selectors["dependencies/arm64"]
	hasOnlineSDKMetadata := r.SDKBinding != nil || (r.DependencyMirror != "" && len(r.Artifacts) > 0)
	if (!hasImagesArchive && !r.IsOnlineDelivery()) || (!hasDepPackages && !hasOnlineSDKMetadata) {
		return fmt.Errorf("CNB release requires complete image indices and native dependency packages")
	}
	return nil
}

// HasImagesArchive reports whether the manifest ships a pre-built images/all archive URL.
func (r *CNBRelease) HasImagesArchive() bool {
	for _, p := range r.Packages {
		if p.Kind == "images" && p.Architecture == "all" {
			return true
		}
	}
	return false
}

// IsOnlineDelivery reports whether the manifest uses direct formal OCI images
// and TOS SDK sources without requiring a pre-built images/all archive on TOS.
func (r *CNBRelease) IsOnlineDelivery() bool {
	if r.HasImagesArchive() {
		return false
	}
	if r.SDKBinding != nil || r.DependencyMirror != "" {
		return true
	}
	return r.OnlineReadiness != nil && r.OnlineReadiness.OfflineArchiveRequired != nil && !*r.OnlineReadiness.OfflineArchiveRequired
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

// ResolveLocalPackage returns the manifest package entry when present, or resolves
// a locally packed archive produced by download-cnb-release.py for an online-delivery
// manifest (verifying its .sha256 sidecar when present and computing its real SHA256).
// Callers still verify full OCI digest / dependency inventory bindings inside the archive.
func (r *CNBRelease) ResolveLocalPackage(dir, kind, arch string) (*CNBReleasePackage, error) {
	pkg, err := r.Package(kind, arch)
	if err == nil {
		return pkg, nil
	}
	if !r.IsOnlineDelivery() {
		return nil, err
	}
	var name string
	switch {
	case kind == "images" && arch == "all":
		name = "cnb-images-all.tar.gz"
	case kind == "dependencies" && (arch == "amd64" || arch == "arm64"):
		name = "cnb-packages-" + arch + ".tar.gz"
	default:
		return nil, err
	}
	fullPath := filepath.Join(dir, name)
	info, statErr := os.Lstat(fullPath)
	if statErr != nil {
		return nil, fmt.Errorf("CNB %s package %s is missing from %s (run scripts/download-cnb-release.py to pack direct OCI/TOS assets): %w", kind, name, dir, statErr)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("CNB package %s is not a regular file", name)
	}
	computed, hashErr := computeFileSHA256(fullPath)
	if hashErr != nil {
		return nil, hashErr
	}
	sidecarPath := fullPath + ".sha256"
	if sidecarInfo, sidecarStatErr := os.Lstat(sidecarPath); sidecarStatErr == nil {
		if !sidecarInfo.Mode().IsRegular() {
			return nil, fmt.Errorf("CNB package checksum sidecar %s is not a regular file", name+".sha256")
		}
		raw, readErr := os.ReadFile(sidecarPath)
		if readErr != nil {
			return nil, readErr
		}
		parts := strings.Fields(string(raw))
		if len(parts) < 1 || len(parts) > 2 || !cnbSHA256Pattern.MatchString(parts[0]) || (len(parts) == 2 && strings.TrimPrefix(parts[1], "*") != name) {
			return nil, fmt.Errorf("invalid CNB package checksum sidecar for %s", name)
		}
		if parts[0] != computed {
			return nil, fmt.Errorf("CNB package %s SHA256 differs from sidecar", name)
		}
	} else if !os.IsNotExist(sidecarStatErr) {
		return nil, sidecarStatErr
	}
	return &CNBReleasePackage{
		Name:         name,
		SHA256:       computed,
		Architecture: arch,
		Kind:         kind,
	}, nil
}

func computeFileSHA256(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
