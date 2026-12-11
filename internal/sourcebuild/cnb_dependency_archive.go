package sourcebuild

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

const maxCNBDependencyMetadataSize = 8 * 1024 * 1024
const maxCNBDependencyMembers = 100000

var dependencySHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type cnbDependencyManifest struct {
	SchemaVersion int               `json:"schema_version"`
	Release       string            `json:"release"`
	Snapshot      string            `json:"snapshot"`
	Images        map[string]string `json:"images"`
	Artifacts     []struct {
		Path          string   `json:"path"`
		SHA256        string   `json:"sha256"`
		Architectures []string `json:"architectures"`
	} `json:"artifacts"`
	Buildpacks []struct {
		Architecture string `json:"arch"`
	} `json:"buildpacks"`
}

// validateCNBDependencyInventory consumes the manifest.json already embedded by
// the release producer. Archive bytes are bound to their actual inventory and
// the fixed image pair; no dependency is fetched or inferred from a language
// version table. SDK payloads are hashed as streams instead of held in memory.
func validateCNBDependencyInventory(archivePath string, release *packages.CNBRelease, arch string) error {
	if release == nil || release.Images["builder"] == "" || release.Images["run"] == "" {
		return fmt.Errorf("fixed CNB images are required for dependency validation")
	}
	if arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("unsupported CNB dependency architecture")
	}
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("invalid CNB dependency gzip: %w", err)
	}
	defer gz.Close()
	archive := tar.NewReader(gz)
	files := map[string]string{}
	seen := map[string]bool{}
	var metadata []byte
	count := 0
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read CNB dependency archive: %w", err)
		}
		count++
		if count > maxCNBDependencyMembers {
			return fmt.Errorf("CNB dependency archive has too many members")
		}
		clean := path.Clean(h.Name)
		if path.IsAbs(h.Name) || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(h.Name, "\\") || (h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir) {
			return fmt.Errorf("unsafe CNB dependency archive member")
		}
		if seen[clean] {
			return fmt.Errorf("duplicate CNB dependency archive member")
		}
		seen[clean] = true
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Name != clean || clean == "." {
			return fmt.Errorf("noncanonical CNB dependency path")
		}
		if clean == "manifest.json" {
			if h.Size <= 0 || h.Size > maxCNBDependencyMetadataSize {
				return fmt.Errorf("CNB dependency manifest exceeds size limit")
			}
			metadata, err = io.ReadAll(io.LimitReader(archive, maxCNBDependencyMetadataSize+1))
			if err != nil {
				return err
			}
			continue
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, archive); err != nil {
			return fmt.Errorf("hash CNB dependency: %w", err)
		}
		files[clean] = hex.EncodeToString(hash.Sum(nil))
	}
	// The gzip trailer can follow tar end-of-archive blocks.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return fmt.Errorf("invalid CNB dependency gzip checksum: %w", err)
	}
	var manifest cnbDependencyManifest
	if len(metadata) == 0 || json.Unmarshal(metadata, &manifest) != nil {
		return fmt.Errorf("CNB dependency archive requires a valid manifest.json")
	}
	if manifest.SchemaVersion != 1 {
		return fmt.Errorf("unsupported CNB dependency inventory schema")
	}
	if release.Snapshot != "" && manifest.Snapshot != release.Snapshot {
		return fmt.Errorf("CNB dependency inventory snapshot differs from fixed release")
	}
	// A platform descriptor may reuse the same image-bound SDK archive across
	// platform releases. The image digests and inventory bind it, not the old
	// packaging release string or an unrelated BuildKit image.
	for _, role := range []string{"builder", "run", "php_builder", "php_run"} {
		ref := release.Images[role]
		if ref == "" {
			continue
		}
		fixedDigest, validFixed := dependencyImageDigest(ref)
		manifestRef := manifest.Images[role]
		if manifestRef == "" {
			// A shared Noble SDK manifest may omit php_builder/php_run when
			// those legacy roles alias the exact same physical Noble image root.
			switch role {
			case "php_builder":
				manifestRef = manifest.Images["builder"]
			case "php_run":
				manifestRef = manifest.Images["run"]
			}
		}
		originalDigest, validOriginal := dependencyImageDigest(manifestRef)
		if !validFixed || !validOriginal || originalDigest != fixedDigest {
			return fmt.Errorf("CNB dependency inventory image %s differs from fixed release", role)
		}
	}
	if len(manifest.Artifacts) == 0 || len(files) != len(manifest.Artifacts) {
		return fmt.Errorf("CNB dependency inventory does not cover every archive resource")
	}
	artifacts := map[string]bool{}
	for _, artifact := range manifest.Artifacts {
		clean := path.Clean(artifact.Path)
		if clean != artifact.Path || clean == "." || clean == ".." || path.IsAbs(clean) || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\\") || clean == "manifest.json" || artifacts[clean] {
			return fmt.Errorf("unsafe or duplicate CNB dependency inventory path")
		}
		artifacts[clean] = true
		if len(artifact.Architectures) != 1 || artifact.Architectures[0] != arch {
			return fmt.Errorf("CNB dependency inventory architecture differs from build node")
		}
		if !dependencySHA256Pattern.MatchString(artifact.SHA256) || files[clean] != artifact.SHA256 {
			return fmt.Errorf("CNB dependency resource checksum differs from inventory")
		}
	}
	for _, buildpack := range manifest.Buildpacks {
		if buildpack.Architecture != arch {
			return fmt.Errorf("CNB buildpack inventory architecture differs from build node")
		}
	}
	if len(release.Artifacts) > 0 {
		expectedArtifacts := map[string]string{}
		for _, a := range release.Artifacts {
			for _, candidate := range a.Architectures {
				if candidate == arch {
					expectedArtifacts[a.Path] = a.SHA256
					break
				}
			}
		}
		if len(expectedArtifacts) != len(files) {
			return fmt.Errorf("CNB dependency archive differs from fixed release artifact inventory")
		}
		for rel, wantSHA := range expectedArtifacts {
			if files[rel] != wantSHA {
				return fmt.Errorf("CNB dependency archive resource differs from fixed release artifact SHA256")
			}
		}
	}
	return nil
}

// SDK manifests retain their original producer image references. A platform may
// select a formal upstream tag or mirror of the same immutable image root; that
// alias must not rewrite the archived SDK inventory or cause a new SDK bundle.
func dependencyImageDigest(reference string) (string, bool) {
	parts := strings.Split(reference, "@")
	if len(reference) > 1024 || len(parts) != 2 || parts[0] == "" || strings.ContainsAny(parts[0], " \t\r\n") || !strings.HasPrefix(parts[1], "sha256:") || !dependencySHA256Pattern.MatchString(strings.TrimPrefix(parts[1], "sha256:")) {
		return "", false
	}
	return parts[1], true
}
