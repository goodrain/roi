package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FetchCNBRelease gets a fixed GitHub release attachment, never latest/main.
func FetchCNBRelease(release string) (*CNBRelease, error) {
	if !cnbReleasePattern.MatchString(release) {
		return nil, fmt.Errorf("CNB download requires a fixed vX.Y.Z-release tag")
	}
	client := newCNBHTTPClient(2 * time.Minute)
	base := "https://github.com/goodrain/rainbond/releases/download/" + release
	return fetchCNBRelease(client, base, release)
}

func fetchCNBRelease(client *http.Client, base, release string) (*CNBRelease, error) {
	read := func(name string, limit int64) ([]byte, error) {
		resp, err := client.Get(base + "/" + name)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("CNB release attachment %s returned HTTP %d", name, resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("CNB release metadata too large")
		}
		return data, nil
	}
	checksum, err := read("cnb-release.json.sha256", 512)
	if err != nil {
		return nil, err
	}
	parts := strings.Fields(string(checksum))
	if len(parts) < 1 || len(parts) > 2 || !cnbSHA256Pattern.MatchString(parts[0]) || (len(parts) == 2 && strings.TrimPrefix(parts[1], "*") != "cnb-release.json") {
		return nil, fmt.Errorf("invalid CNB release checksum")
	}
	data, err := read("cnb-release.json", maxCNBReleaseManifestSize)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != parts[0] {
		return nil, fmt.Errorf("CNB release manifest SHA256 mismatch")
	}
	var r CNBRelease
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if err := r.Validate(release); err != nil {
		return nil, err
	}
	r.ManifestSHA256 = parts[0]
	r.rawManifest = data
	return &r, nil
}

// DownloadPackages returns the fixed HTTP archives declared in the release.
// Legacy offline releases provide one complete index archive plus native
// dependency archives; direct online-delivery releases provide native
// dependency archives here while OCI images are packed via download-cnb-release.py.
func (r *CNBRelease) DownloadPackages(arch string) ([]Package, error) {
	if arch != "amd64" && arch != "arm64" && arch != "all" {
		return nil, fmt.Errorf("invalid CNB download architecture")
	}
	selected := []CNBReleasePackage{}
	names := map[string]bool{}
	if images, err := r.Package("images", "all"); err == nil {
		selected = append(selected, *images)
		names[images.Name] = true
	} else if !r.IsOnlineDelivery() {
		return nil, err
	}
	arches := []string{arch}
	if arch == "all" {
		arches = []string{"amd64", "arm64"}
	}
	for _, a := range arches {
		p, err := r.Package("dependencies", a)
		if err != nil {
			if r.IsOnlineDelivery() {
				return nil, fmt.Errorf("CNB release %s uses direct OCI/TOS SDK delivery without pre-built HTTP tarballs for %s; run scripts/download-cnb-release.py --release %s --architecture %s", r.Release, a, r.Release, arch)
			}
			return nil, err
		}
		if !names[p.Name] {
			selected = append(selected, *p)
			names[p.Name] = true
		}
	}
	packages := make([]Package, 0, len(selected))
	for _, p := range selected {
		packages = append(packages, Package{Name: p.Name, Component: "sourcebuild", Version: r.Release, Arch: p.Architecture, URLs: []string{p.URL}, SHA256: p.SHA256, LocalPath: p.Name, Required: true})
	}
	return packages, nil
}

// CheckDestination prevents mixing releases in one offline directory.
func (r *CNBRelease) CheckDestination(dir string) error {
	path := filepath.Join(dir, "cnb-release.json")
	existing, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	hash := sha256.Sum256(existing)
	if hex.EncodeToString(hash[:]) != r.ManifestSHA256 {
		return fmt.Errorf("offline directory contains another CNB release; use a new output directory")
	}
	return nil
}

// Save records the original manifest only after all package downloads succeed.
func (r *CNBRelease) Save(dir string) error {
	if len(r.rawManifest) == 0 {
		return fmt.Errorf("CNB release has no verified original manifest")
	}
	if err := r.CheckDestination(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	write := func(name string, data []byte) error {
		f, err := os.CreateTemp(dir, ".cnb-release-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if _, err := f.Write(data); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return os.Rename(f.Name(), filepath.Join(dir, name))
	}
	if err := write("cnb-release.json.sha256", []byte(r.ManifestSHA256+"  cnb-release.json\n")); err != nil {
		return err
	}
	return write("cnb-release.json", r.rawManifest)
}
