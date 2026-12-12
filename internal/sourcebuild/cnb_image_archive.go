package sourcebuild

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

const cnbCapabilitiesLabel = "io.rainbond.cnb.capabilities"
const maxCNBImageMetadata = 16 * 1024 * 1024

var cnbCapabilitySnapshotPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Only metadata is retained in memory. Layers are streamed through SHA256 and
// never unpacked or changed, so the original image identity includes its Labels.
type cnbArchiveBlob struct {
	size int64
	json []byte
}

type cnbOCIDescriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations"`
	Platform    *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
	} `json:"platform"`
}

type cnbOCIManifest struct {
	SchemaVersion int                `json:"schemaVersion"`
	MediaType     string             `json:"mediaType"`
	Manifests     []cnbOCIDescriptor `json:"manifests"`
	Config        *cnbOCIDescriptor  `json:"config"`
	Layers        []cnbOCIDescriptor `json:"layers"`
	Blobs         []cnbOCIDescriptor `json:"blobs"`
	Subject       *cnbOCIDescriptor  `json:"subject"`
}

func verifyCNBImageArchive(filename string, release *packages.CNBRelease) error {
	return verifyCNBImageArchiveForArchitectures(filename, release, nil)
}

func verifyCNBImageArchiveForArchitectures(filename string, release *packages.CNBRelease, requiredArchitectures []string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("CNB images require a complete gzip OCI layout: %w", err)
	}
	defer gz.Close()
	archive := tar.NewReader(gz)
	blobs := map[string]cnbArchiveBlob{}
	files := map[string][]byte{}
	var retained int
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if name != h.Name || path.IsAbs(name) || strings.Contains(name, "\\") || strings.HasPrefix(name, "../") || name == ".." {
			return fmt.Errorf("unsafe CNB OCI archive path")
		}
		if h.Typeflag == tar.TypeDir && (name == "blobs" || name == "blobs/sha256") {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf("CNB OCI archive requires regular files")
		}
		if name == "index.json" || name == "oci-layout" {
			if _, exists := files[name]; exists || h.Size > maxCNBImageMetadata {
				return fmt.Errorf("duplicate or oversized CNB OCI metadata")
			}
			data, err := io.ReadAll(archive)
			if err != nil {
				return err
			}
			files[name] = data
			continue
		}
		if !strings.HasPrefix(name, "blobs/sha256/") || len(name) != len("blobs/sha256/")+64 {
			return fmt.Errorf("unexpected CNB OCI archive member")
		}
		expected := strings.TrimPrefix(name, "blobs/sha256/")
		if len(expected) != 64 || strings.Trim(expected, "0123456789abcdef") != "" {
			return fmt.Errorf("invalid CNB OCI blob digest")
		}
		digest := "sha256:" + expected
		if _, exists := blobs[digest]; exists {
			return fmt.Errorf("duplicate CNB OCI blob")
		}
		hash := sha256.New()
		stream := io.TeeReader(archive, hash)
		// Metadata is JSON; inspect a bounded prefix and stream the remainder.
		prefix, err := io.ReadAll(io.LimitReader(stream, maxCNBImageMetadata+1))
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, stream); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != expected {
			return fmt.Errorf("CNB OCI blob SHA256 mismatch")
		}
		var data []byte
		trimmed := bytes.TrimSpace(prefix)
		if len(prefix) <= maxCNBImageMetadata && len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(prefix) {
			retained += len(prefix)
			if retained > 64*1024*1024 {
				return fmt.Errorf("CNB OCI metadata exceeds memory bound")
			}
			data = prefix
		}
		blobs[digest] = cnbArchiveBlob{size: h.Size, json: data}
		if len(blobs) > 50000 {
			return fmt.Errorf("CNB OCI graph exceeds its bound")
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return fmt.Errorf("CNB OCI gzip checksum: %w", err)
	}
	var layout struct {
		Version string `json:"imageLayoutVersion"`
	}
	if json.Unmarshal(files["oci-layout"], &layout) != nil || layout.Version != "1.0.0" {
		return fmt.Errorf("CNB images require OCI layout version 1.0.0")
	}
	if release == nil || len(release.Images) == 0 {
		return fmt.Errorf("CNB OCI root must identify the complete fixed image set")
	}
	uniqueRefs := map[string]bool{}
	for _, ref := range release.Images {
		uniqueRefs[ref] = true
	}
	var root cnbOCIManifest
	if json.Unmarshal(files["index.json"], &root) != nil || root.SchemaVersion != 2 || (len(root.Manifests) != len(release.Images) && len(root.Manifests) != len(uniqueRefs)) {
		return fmt.Errorf("CNB OCI root must identify the complete fixed image set")
	}
	deduplicated := len(root.Manifests) == len(uniqueRefs) && len(uniqueRefs) < len(release.Images)
	used := map[string]bool{}
	remaining := map[string]bool{}
	for role := range release.Images {
		remaining[role] = true
	}
	for _, descriptor := range root.Manifests {
		candidates := make([]string, 0, len(remaining))
		for candidate := range remaining {
			candidates = append(candidates, candidate)
		}
		sort.Strings(candidates)
		matched := []string{}
		for _, candidate := range candidates {
			parts := strings.SplitN(release.Images[candidate], "@", 2)
			if len(parts) == 2 && parts[1] == descriptor.Digest && (descriptor.Annotations["io.containerd.image.name"] == parts[0] || descriptor.Annotations["org.opencontainers.image.ref.name"] == parts[0]) {
				matched = append(matched, candidate)
				if !deduplicated {
					break
				}
			}
		}
		if len(matched) == 0 {
			return fmt.Errorf("CNB OCI import reference differs from fixed release")
		}
		for _, role := range matched {
			delete(remaining, role)
			arches := map[string]string{}
			identity := ""
			if err := verifyCNBImageGraph(descriptor, blobs, used, role, release.Snapshot, arches, &identity, 0); err != nil {
				return fmt.Errorf("verify CNB %s OCI graph: %w", role, err)
			}
			if len(arches) == 0 {
				return fmt.Errorf("CNB %s has no supported Linux image config", role)
			}
			if role == "builder" || role == "run" {
				for _, arch := range requiredArchitectures {
					if arches[arch] == "" {
						return fmt.Errorf("CNB %s lacks the actual %s chaos-node architecture", role, arch)
					}
				}
			}
			for arch, images := range release.ImagesByArch {
				if ref := images[role]; ref != "" && !strings.HasSuffix(ref, "@"+arches[arch]) {
					return fmt.Errorf("CNB %s child digest differs for %s", role, arch)
				}
			}
			for arch, childDigest := range release.ImageChildren[role] {
				if childDigest != "" && arches[arch] != childDigest {
					return fmt.Errorf("CNB %s child digest differs for %s", role, arch)
				}
			}
		}
	}
	if len(remaining) != 0 || len(used) != len(blobs) {
		return fmt.Errorf("CNB OCI archive has missing or unreferenced blobs")
	}
	return nil
}

func cnbArchiveDescriptor(descriptor cnbOCIDescriptor, blobs map[string]cnbArchiveBlob, used map[string]bool) (cnbArchiveBlob, error) {
	blob, ok := blobs[descriptor.Digest]
	if !ok || descriptor.Size < 0 || blob.size != descriptor.Size {
		return blob, fmt.Errorf("missing or size-mismatched OCI descriptor blob")
	}
	used[descriptor.Digest] = true
	return blob, nil
}

func verifyCNBImageGraph(descriptor cnbOCIDescriptor, blobs map[string]cnbArchiveBlob, used map[string]bool, role, expectedSnapshot string, arches map[string]string, identity *string, depth int) error {
	if depth > 64 {
		return fmt.Errorf("OCI graph depth exceeds its bound")
	}
	blob, err := cnbArchiveDescriptor(descriptor, blobs, used)
	if err != nil {
		return err
	}
	var manifest cnbOCIManifest
	if len(blob.json) == 0 || json.Unmarshal(blob.json, &manifest) != nil || manifest.SchemaVersion != 2 || (manifest.MediaType != "" && manifest.MediaType != descriptor.MediaType) {
		return fmt.Errorf("invalid OCI manifest metadata")
	}
	switch descriptor.MediaType {
	case "application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json":
		if len(manifest.Manifests) == 0 {
			return fmt.Errorf("empty OCI image index")
		}
		for _, child := range manifest.Manifests {
			if err := verifyCNBImageGraph(child, blobs, used, role, expectedSnapshot, arches, identity, depth+1); err != nil {
				return err
			}
		}
	case "application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json":
		if manifest.Config == nil {
			return fmt.Errorf("OCI image config is absent")
		}
		config, err := cnbArchiveDescriptor(*manifest.Config, blobs, used)
		if err != nil {
			return err
		}
		var image struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
			Config       struct {
				Labels map[string]string `json:"Labels"`
			} `json:"config"`
		}
		if len(config.json) == 0 || json.Unmarshal(config.json, &image) != nil {
			return fmt.Errorf("invalid OCI image config")
		}
		if descriptor.Platform != nil && (descriptor.Platform.OS != image.OS || descriptor.Platform.Architecture != image.Architecture) {
			return fmt.Errorf("OCI platform differs from actual image config")
		}
		if image.OS == "linux" {
			if image.Architecture != "amd64" && image.Architecture != "arm64" {
				return fmt.Errorf("unsupported actual CNB Linux architecture")
			}
			if _, exists := arches[image.Architecture]; exists {
				return fmt.Errorf("duplicate CNB image architecture")
			}
			arches[image.Architecture] = descriptor.Digest
			if role == "builder" || role == "php_builder" {
				id, snapshot, err := validateCNBCapabilityLabel(image.Config.Labels[cnbCapabilitiesLabel], image.Architecture, role)
				if err != nil {
					return err
				}
				if expectedSnapshot != "" && snapshot != expectedSnapshot {
					return fmt.Errorf("Builder capability snapshot differs from fixed release")
				}
				if *identity != "" && *identity != id {
					return fmt.Errorf("Builder capability identity differs across architectures")
				}
				*identity = id
			}
		}
		for _, layer := range manifest.Layers {
			if _, err := cnbArchiveDescriptor(layer, blobs, used); err != nil {
				return err
			}
		}
	case "application/vnd.oci.artifact.manifest.v1+json":
		for _, item := range manifest.Blobs {
			if _, err := cnbArchiveDescriptor(item, blobs, used); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported OCI manifest media type")
	}
	if manifest.Subject != nil {
		subjectIdentity := ""
		return verifyCNBImageGraph(*manifest.Subject, blobs, used, role, expectedSnapshot, map[string]string{}, &subjectIdentity, depth+1)
	}
	return nil
}

type cnbCapabilityVersion struct {
	Version string `json:"version"`
	Default *bool  `json:"default"`
}

func validateJSONNoDuplicateKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := checkJSONValueNoDuplicateKeys(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON token")
	}
	return nil
}

func checkJSONValueNoDuplicateKeys(dec *json.Decoder, depth int) error {
	if depth > 32 {
		return fmt.Errorf("JSON nesting depth exceeds limit")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := keyTok.(string)
			if !ok {
				return fmt.Errorf("expected JSON object key")
			}
			if seen[key] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = true
			if err := checkJSONValueNoDuplicateKeys(dec, depth+1); err != nil {
				return err
			}
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim('}') {
			return fmt.Errorf("unterminated JSON object")
		}
	case '[':
		for dec.More() {
			if err := checkJSONValueNoDuplicateKeys(dec, depth+1); err != nil {
				return err
			}
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim(']') {
			return fmt.Errorf("unterminated JSON array")
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter %v", delim)
	}
	return nil
}

func validateCNBCapabilityLabel(raw, architecture, role string) (string, string, error) {
	if len(raw) == 0 || len(raw) > 64*1024 {
		return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
	}
	if err := validateJSONNoDuplicateKeys([]byte(raw)); err != nil {
		return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
	}
	var label struct {
		SchemaVersion int                               `json:"schema_version"`
		Release       string                            `json:"release"`
		Snapshot      string                            `json:"snapshot"`
		Architecture  string                            `json:"architecture"`
		ImageRole     string                            `json:"image_role"`
		Languages     map[string][]cnbCapabilityVersion `json:"languages"`
	}
	if json.Unmarshal([]byte(raw), &label) != nil || label.Architecture != architecture || len(label.Languages) == 0 {
		return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
	}
	var identity string
	switch label.SchemaVersion {
	case 1, 2:
		if label.Release == "" || label.Snapshot == "" {
			return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
		}
		if label.ImageRole != "" && label.ImageRole != role && !(role == "php_builder" && label.ImageRole == "builder") {
			return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
		}
		identity = label.Release + "/" + label.Snapshot
	case 3:
		var strict struct {
			SchemaVersion int                               `json:"schema_version"`
			Snapshot      string                            `json:"snapshot"`
			Architecture  string                            `json:"architecture"`
			Languages     map[string][]cnbCapabilityVersion `json:"languages"`
		}
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&strict); err != nil {
			return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
		}
		if !cnbCapabilitySnapshotPattern.MatchString(strict.Snapshot) {
			return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
		}
		identity = strict.Snapshot
	default:
		return "", "", fmt.Errorf("missing or invalid Builder capability Labels")
	}
	for language, versions := range label.Languages {
		if language == "" || len(versions) == 0 || len(versions) > 2048 {
			return "", "", fmt.Errorf("invalid Builder capability language")
		}
		seen := map[string]bool{}
		defaults := 0
		for _, entry := range versions {
			if entry.Version == "" || len(entry.Version) > 128 || entry.Default == nil || seen[entry.Version] {
				return "", "", fmt.Errorf("invalid Builder capability version")
			}
			seen[entry.Version] = true
			if *entry.Default {
				defaults++
			}
		}
		if defaults != 1 {
			return "", "", fmt.Errorf("Builder capability language requires exactly one default")
		}
	}
	return identity, label.Snapshot, nil
}
