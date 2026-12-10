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
	"sort"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

const fixtureIndexType = "application/vnd.oci.image.index.v1+json"
const fixtureManifestType = "application/vnd.oci.image.manifest.v1+json"
const fixtureConfigType = "application/vnd.oci.image.config.v1+json"

type imageArchiveFixture struct {
	files    map[string][]byte
	images   map[string]string
	children map[string]map[string]string
}

func newImageArchiveFixture(t *testing.T, broken string) imageArchiveFixture {
	t.Helper()
	f := imageArchiveFixture{files: map[string][]byte{"oci-layout": []byte(`{"imageLayoutVersion":"1.0.0"}`)}, images: map[string]string{}, children: map[string]map[string]string{}}
	roots := []map[string]any{}
	blob := func(body any, media string) map[string]any {
		data, ok := body.([]byte)
		if !ok {
			var err error
			data, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		if broken == "whitespace" {
			data = append([]byte(" \n\t"), data...)
		}
		hash := sha256.Sum256(data)
		digest := "sha256:" + hex.EncodeToString(hash[:])
		f.files["blobs/sha256/"+digest[7:]] = data
		return map[string]any{"mediaType": media, "digest": digest, "size": len(data)}
	}
	for _, role := range []string{"builder", "run"} {
		platforms := []map[string]any{}
		for _, arch := range []string{"amd64", "arm64"} {
			caps := map[string]any{"schema_version": 1, "release": "0.0.172", "snapshot": "0123456789abcdef", "architecture": arch, "languages": map[string]any{"nodejs": []map[string]any{{"version": "24.13.0", "default": true}}}}
			if broken == "label-arch" && arch == "arm64" {
				caps["architecture"] = "amd64"
			}
			if broken == "no-default" {
				caps["languages"] = map[string]any{"nodejs": []map[string]any{{"version": "24.13.0", "default": false}}}
			}
			label, _ := json.Marshal(caps)
			labels := map[string]string{"io.rainbond.cnb.capabilities": string(label), "existing.label": "preserved"}
			if broken == "missing-label" && arch == "arm64" {
				delete(labels, "io.rainbond.cnb.capabilities")
			}
			if broken == "invalid-label" {
				labels["io.rainbond.cnb.capabilities"] = "{}"
			}
			config := blob(map[string]any{"os": "linux", "architecture": arch, "config": map[string]any{"Labels": labels, "Env": []string{"preserved=yes"}}}, fixtureConfigType)
			layer := blob([]byte("unchanged-layer-"+arch), "application/vnd.oci.image.layer.v1.tar+gzip")
			if broken == "missing-layer" {
				delete(f.files, "blobs/sha256/"+layer["digest"].(string)[7:])
			}
			if broken == "wrong-size" {
				layer["size"] = 99
			}
			child := blob(map[string]any{"schemaVersion": 2, "mediaType": fixtureManifestType, "config": config, "layers": []map[string]any{layer}}, fixtureManifestType)
			child["platform"] = map[string]any{"os": "linux", "architecture": arch}
			if broken == "platform" {
				child["platform"] = map[string]any{"os": "linux", "architecture": "s390x"}
			}
			platforms = append(platforms, child)
			if f.children[arch] == nil {
				f.children[arch] = map[string]string{}
			}
			f.children[arch][role] = child["digest"].(string)
		}
		root := blob(map[string]any{"schemaVersion": 2, "mediaType": fixtureIndexType, "manifests": platforms}, fixtureIndexType)
		source := "registry.example.invalid/cnb/ubuntu-noble-" + role + ":0.0.172"
		f.images[role] = source + "@" + root["digest"].(string)
		root["annotations"] = map[string]string{"io.containerd.image.name": source, "org.opencontainers.image.ref.name": source}
		if broken == "source-alias" {
			root["annotations"] = map[string]string{"io.containerd.image.name": "unrelated:tag"}
		}
		roots = append(roots, root)
	}
	data, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": roots})
	f.files["index.json"] = data
	if broken == "corrupt-blob" {
		for name := range f.files {
			if strings.HasPrefix(name, "blobs/") {
				f.files[name] = []byte("modified")
				break
			}
		}
	}
	return f
}

func (f imageArchiveFixture) archive(t *testing.T) []byte {
	t.Helper()
	var body bytes.Buffer
	gz := gzip.NewWriter(&body)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(f.files))
	for name := range f.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := f.files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func TestCNBImageArchivePreservesCompletePinnedGraphAndBuilderLabels(t *testing.T) {
	for _, broken := range []string{"none", "whitespace", "missing-label", "invalid-label", "label-arch", "no-default", "missing-layer", "wrong-size", "platform", "source-alias", "corrupt-blob"} {
		t.Run(broken, func(t *testing.T) {
			f := newImageArchiveFixture(t, broken)
			file := filepath.Join(t.TempDir(), "images.tar.gz")
			data := f.archive(t)
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			err := verifyCNBImageArchive(file, &packages.CNBRelease{Images: f.images})
			if (err == nil) != (broken == "none" || broken == "whitespace") {
				t.Fatalf("fixture %s: %v", broken, err)
			}
			after, _ := os.ReadFile(file)
			if !bytes.Equal(data, after) {
				t.Fatal("validation mutated original archive")
			}
		})
	}
}

func TestReleaseImageReferencesPublishCustomerPairWithOriginalNamesAndTags(t *testing.T) {
	service, _, _ := newTestService(t)
	external := &service.config.Cluster.Registry.External
	external.Enabled = true
	external.Domain = "registry.example.invalid:5443"
	external.Namespace = "customer/platform"
	external.Scheme = "https"
	f := newImageArchiveFixture(t, "none")
	service.cnbRelease = &packages.CNBRelease{Images: f.images}
	for _, ref := range service.releaseImageReferences() {
		want := "registry.example.invalid:5443/customer/platform/ubuntu-noble-" + ref.Role + ":0.0.172"
		if ref.Target != want || !ref.PushToRegistry || !strings.HasSuffix(f.images[ref.Role], "@"+ref.Digest) {
			t.Fatalf("pair reference lost customer target or identity: %+v", ref)
		}
	}
}

func TestCNBImageArchiveRequiresActualNodeArchitectureAndPinnedChild(t *testing.T) {
	f := newImageArchiveFixture(t, "none")
	file := filepath.Join(t.TempDir(), "images.tar.gz")
	if err := os.WriteFile(file, f.archive(t), 0600); err != nil {
		t.Fatal(err)
	}
	release := &packages.CNBRelease{Images: f.images, ImagesByArch: map[string]map[string]string{}}
	for arch, roles := range f.children {
		release.ImagesByArch[arch] = map[string]string{}
		for role, digest := range roles {
			release.ImagesByArch[arch][role] = strings.Split(f.images[role], "@")[0] + "@" + digest
		}
	}
	if err := verifyCNBImageArchiveForArchitectures(file, release, []string{"amd64", "arm64"}); err != nil {
		t.Fatal(err)
	}
	if err := verifyCNBImageArchiveForArchitectures(file, release, []string{"s390x"}); err == nil {
		t.Fatal("unsupported chaos architecture accepted")
	}
	release.ImagesByArch["arm64"]["builder"] = strings.Split(f.images["builder"], "@")[0] + "@sha256:" + strings.Repeat("0", 64)
	if err := verifyCNBImageArchive(file, release); err == nil {
		t.Fatal("mismatched child digest accepted")
	}
}

func TestCNBImageArchiveRejectsUnsafeAndIncompleteLayout(t *testing.T) {
	for _, broken := range []string{"layout", "index", "unreferenced", "traversal", "link", "gzip"} {
		t.Run(broken, func(t *testing.T) {
			f := newImageArchiveFixture(t, "none")
			switch broken {
			case "layout":
				delete(f.files, "oci-layout")
			case "index":
				f.files["index.json"] = []byte(`{"schemaVersion":2,"manifests":[]}`)
			case "unreferenced":
				data := []byte("unreferenced")
				hash := sha256.Sum256(data)
				f.files["blobs/sha256/"+hex.EncodeToString(hash[:])] = data
			case "traversal":
				f.files["../escape"] = []byte("unsafe")
			}
			data := f.archive(t)
			if broken == "link" {
				var body bytes.Buffer
				gz := gzip.NewWriter(&body)
				archive := tar.NewWriter(gz)
				archive.WriteHeader(&tar.Header{Name: "oci-layout", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
				archive.Close()
				gz.Close()
				data = body.Bytes()
			}
			if broken == "gzip" {
				data[len(data)-5] ^= 0xff
			}
			file := filepath.Join(t.TempDir(), "images.tar.gz")
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := verifyCNBImageArchive(file, &packages.CNBRelease{Images: f.images}); err == nil {
				t.Fatalf("unsafe %s archive accepted", broken)
			}
		})
	}
}

func TestReleaseImagesPublishBothCompleteCustomerIndicesAndFailAsPair(t *testing.T) {
	for _, broken := range []string{"none", "builder-push", "run-push", "builder-fetch", "builder-digest"} {
		t.Run(broken, func(t *testing.T) {
			service, nodes, manager := newTestService(t)
			service.config.Cluster.Registry.External.Enabled = true
			service.config.Cluster.Registry.External.Domain = "registry.example.invalid:5443"
			service.config.Cluster.Registry.External.Namespace = "customer/platform"
			service.config.Cluster.Registry.External.Scheme = "https"
			service.cnbReleaseDir = t.TempDir()
			f := newImageArchiveFixture(t, "none")
			data := f.archive(t)
			hash := sha256.Sum256(data)
			sha := hex.EncodeToString(hash[:])
			service.cnbRelease = &packages.CNBRelease{Images: f.images, Packages: []packages.CNBReleasePackage{{Name: "images.tar.gz", Kind: "images", Architecture: "all", SHA256: sha}}}
			if err := os.WriteFile(filepath.Join(service.cnbReleaseDir, "images.tar.gz"), data, 0600); err != nil {
				t.Fatal(err)
			}
			conn := manager.connections[nodes[0].Name]
			conn.results["sha256sum "+shellQuote("/tmp/roi-cnb-"+sha+".tar.gz")+" 2>/dev/null | cut -d ' ' -f1"] = commandResult{stdout: sha}
			for _, ref := range service.releaseImageReferences() {
				for _, alias := range []string{ref.Source, ref.Target} {
					cmd := releaseCTR + " images ls " + shellQuote("name=="+alias) + " | awk 'NR == 2 {print $3}'"
					digest := ref.Digest
					if broken == "builder-digest" && ref.Role == "builder" && alias == ref.Target {
						digest = "sha256:" + strings.Repeat("0", 64)
					}
					conn.results[cmd] = commandResult{stdout: digest}
				}
				push := releaseCTR + " images push " + ctrRegistryFlags(service.cnbRegistryTarget()) + "--user " + shellQuote(":") + " " + shellQuote(ref.Target)
				if broken == ref.Role+"-push" {
					conn.results[push] = commandResult{err: os.ErrPermission}
				}
				if broken == "builder-fetch" && ref.Role == "builder" {
					conn.results[releaseRegistryFetchCommand(ref, service.cnbRegistryTarget())] = commandResult{err: os.ErrPermission}
				}
			}
			err := service.loadReleaseImages(nodes)
			if (err == nil) != (broken == "none") {
				t.Fatalf("publish pair %s: %v", broken, err)
			}
			if broken == "none" {
				for _, ref := range service.releaseImageReferences() {
					if !containsCommandSubstring(conn.commands, "images push --user ':' "+shellQuote(ref.Target)) {
						t.Fatalf("missing complete %s push", ref.Role)
					}
					if !containsCommand(conn.commands, releaseRegistryFetchCommand(ref, service.cnbRegistryTarget())) {
						t.Fatalf("missing authenticated %s remote digest verification", ref.Role)
					}
				}
			}
		})
	}
}
