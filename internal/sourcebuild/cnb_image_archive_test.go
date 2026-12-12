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
			// Approved schema 3 contract: language capabilities and SDK snapshot;
			// platform/upstream image versions belong to other image metadata.
			if strings.HasPrefix(broken, "schema3") {
				caps["schema_version"] = 3
				delete(caps, "release")
				if broken == "schema3-crossarch" && arch == "arm64" {
					caps["snapshot"] = "fedcba9876543210"
				}
				if broken == "schema3-missing-snapshot" {
					delete(caps, "snapshot")
				}
			}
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
					conn.results[cmd] = commandResult{stdout: ref.Digest}
				}
				remoteSum := strings.TrimPrefix(ref.Digest, "sha256:")
				if broken == "builder-digest" && ref.Role == "builder" {
					remoteSum = strings.Repeat("0", 64)
				}
				conn.results[releaseRegistryDigestCommand(ref, service.cnbRegistryTarget())] = commandResult{stdout: remoteSum}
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
					if !containsCommand(conn.commands, releaseRegistryDigestCommand(ref, service.cnbRegistryTarget())) {
						t.Fatalf("missing remote fetch-object %s digest verification", ref.Role)
					}
				}
			}
		})
	}
}

func TestCNBImageArchiveReadsSnapshotOnlySchema3(t *testing.T) {
	for _, mode := range []string{"schema3", "schema3-crossarch", "schema3-missing-snapshot", "schema3-descriptor-mismatch"} {
		t.Run(mode, func(t *testing.T) {
			f := newImageArchiveFixture(t, mode)
			file := filepath.Join(t.TempDir(), "images.tar.gz")
			if err := os.WriteFile(file, f.archive(t), 0600); err != nil {
				t.Fatal(err)
			}
			release := &packages.CNBRelease{Images: f.images, Snapshot: "0123456789abcdef"}
			if mode == "schema3-descriptor-mismatch" {
				release.Snapshot = "fedcba9876543210"
			}
			err := verifyCNBImageArchive(file, release)
			if (err == nil) != (mode == "schema3") {
				t.Fatalf("snapshot-only schema 3 %s: %v", mode, err)
			}
		})
	}
}

func TestValidateCNBCapabilityLabelSchemaVersionsAndDuplicates(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		arch     string
		role     string
		wantID   string
		wantSnap string
		wantErr  bool
	}{
		{
			name:     "schema1-valid",
			raw:      `{"schema_version":1,"release":"0.0.172","snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":true}]}}`,
			arch:     "amd64",
			role:     "builder",
			wantID:   "0.0.172/0123456789abcdef",
			wantSnap: "0123456789abcdef",
		},
		{
			name:    "schema1-missing-release",
			raw:     `{"schema_version":1,"snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":true}]}}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:     "schema2-valid-with-legacy-metadata",
			raw:      `{"schema_version":2,"release":"0.0.238","snapshot":"0123456789abcdef","architecture":"arm64","image_role":"builder","paired_run":"registry.example.invalid/cnb/ubuntu-noble-run:0.0.238","languages":{"java":[{"version":"21","default":true}],"php":[{"version":"8.3","default":true}]}}`,
			arch:     "arm64",
			role:     "builder",
			wantID:   "0.0.238/0123456789abcdef",
			wantSnap: "0123456789abcdef",
		},
		{
			name:     "schema2-shared-noble-php-role",
			raw:      `{"schema_version":2,"release":"0.0.238","snapshot":"0123456789abcdef","architecture":"amd64","image_role":"builder","languages":{"nodejs":[{"version":"24.13.0","default":true}],"php":[{"version":"8.3","default":true}]}}`,
			arch:     "amd64",
			role:     "php_builder",
			wantID:   "0.0.238/0123456789abcdef",
			wantSnap: "0123456789abcdef",
		},
		{
			name:    "schema2-builder-cannot-use-php-role",
			raw:     `{"schema_version":2,"release":"0.0.238","snapshot":"0123456789abcdef","architecture":"amd64","image_role":"php_builder","languages":{"php":[{"version":"8.3","default":true}]}}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:     "schema3-shared-noble-all-languages-builder",
			raw:      `{"architecture":"amd64","languages":{"dotnet":[{"default":true,"version":"8.0"}],"golang":[{"default":true,"version":"1.24"}],"java":[{"default":true,"version":"21"}],"nodejs":[{"default":true,"version":"24.13.0"}],"php":[{"default":true,"version":"8.3"}],"python":[{"default":true,"version":"3.12"}]},"schema_version":3,"snapshot":"0123456789abcdef"}`,
			arch:     "amd64",
			role:     "builder",
			wantID:   "0123456789abcdef",
			wantSnap: "0123456789abcdef",
		},
		{
			name:     "schema3-shared-noble-php-builder-role",
			raw:      `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"version":"24.13.0"}],"php":[{"default":true,"version":"8.3"}]},"schema_version":3,"snapshot":"0123456789abcdef"}`,
			arch:     "amd64",
			role:     "php_builder",
			wantID:   "0123456789abcdef",
			wantSnap: "0123456789abcdef",
		},
		{
			name:    "schema3-bad-snapshot-uppercase",
			raw:     `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"version":"24.13.0"}]},"schema_version":3,"snapshot":"0123456789ABCDEF"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "schema3-bad-snapshot-length",
			raw:     `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"version":"24.13.0"}]},"schema_version":3,"snapshot":"0123456789abcde"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "schema3-rejects-release",
			raw:     `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"version":"24.13.0"}]},"release":"0.0.238","schema_version":3,"snapshot":"0123456789abcdef"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "schema3-rejects-paired-run",
			raw:     `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"version":"24.13.0"}]},"paired_run":"registry.example.invalid/cnb/run:0.0.238","schema_version":3,"snapshot":"0123456789abcdef"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "schema3-rejects-image-role",
			raw:     `{"architecture":"amd64","image_role":"builder","languages":{"nodejs":[{"default":true,"version":"24.13.0"}]},"schema_version":3,"snapshot":"0123456789abcdef"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "schema3-rejects-upstream",
			raw:     `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"version":"24.13.0"}]},"schema_version":3,"snapshot":"0123456789abcdef","upstream":"paketobuildpacks/builder-jammy-base"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "schema3-rejects-extra-version-field",
			raw:     `{"architecture":"amd64","languages":{"nodejs":[{"default":true,"extra":"nope","version":"24.13.0"}]},"schema_version":3,"snapshot":"0123456789abcdef"}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "duplicate-top-level-key",
			raw:     `{"schema_version":3,"schema_version":3,"snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":true}]}}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "duplicate-language-key",
			raw:     `{"schema_version":3,"snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":true}],"nodejs":[{"version":"22.0.0","default":true}]}}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "duplicate-version-field-key",
			raw:     `{"schema_version":3,"snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":false,"default":true}]}}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "trailing-json-token",
			raw:     `{"schema_version":3,"snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":true}]}}{}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
		{
			name:    "unsupported-schema-version-4",
			raw:     `{"schema_version":4,"snapshot":"0123456789abcdef","architecture":"amd64","languages":{"nodejs":[{"version":"24.13.0","default":true}]}}`,
			arch:    "amd64",
			role:    "builder",
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, snap, err := validateCNBCapabilityLabel(tc.raw, tc.arch, tc.role)
			if (err != nil) != tc.wantErr {
				t.Fatalf("case %s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
			}
			if !tc.wantErr && (id != tc.wantID || snap != tc.wantSnap) {
				t.Fatalf("case %s: got (%q, %q), want (%q, %q)", tc.name, id, snap, tc.wantID, tc.wantSnap)
			}
		})
	}
}

func TestCNBImageArchiveSharedNoblePHPAlias(t *testing.T) {
	for _, mode := range []string{"deduplicated-index", "aliased-index", "drifted-php-digest"} {
		t.Run(mode, func(t *testing.T) {
			shared := imageArchiveFixture{
				files:    map[string][]byte{"oci-layout": []byte(`{"imageLayoutVersion":"1.0.0"}`)},
				images:   map[string]string{},
				children: map[string]map[string]string{},
			}
			blob := func(body any, media string) map[string]any {
				data, ok := body.([]byte)
				if !ok {
					var err error
					data, err = json.Marshal(body)
					if err != nil {
						t.Fatal(err)
					}
				}
				hash := sha256.Sum256(data)
				digest := "sha256:" + hex.EncodeToString(hash[:])
				shared.files["blobs/sha256/"+digest[7:]] = data
				return map[string]any{"mediaType": media, "digest": digest, "size": len(data)}
			}
			roots := []map[string]any{}
			for _, role := range []string{"builder", "run"} {
				platforms := []map[string]any{}
				for _, arch := range []string{"amd64", "arm64"} {
					caps := map[string]any{
						"schema_version": 3,
						"snapshot":       "0123456789abcdef",
						"architecture":   arch,
						"languages": map[string]any{
							"nodejs": []map[string]any{{"version": "24.13.0", "default": true}},
							"php":    []map[string]any{{"version": "8.3", "default": true}},
						},
					}
					label, _ := json.Marshal(caps)
					config := blob(map[string]any{
						"os":           "linux",
						"architecture": arch,
						"config":       map[string]any{"Labels": map[string]string{cnbCapabilitiesLabel: string(label)}},
					}, fixtureConfigType)
					layer := blob([]byte("shared-noble-"+role+"-"+arch), "application/vnd.oci.image.layer.v1.tar+gzip")
					child := blob(map[string]any{"schemaVersion": 2, "mediaType": fixtureManifestType, "config": config, "layers": []map[string]any{layer}}, fixtureManifestType)
					child["platform"] = map[string]any{"os": "linux", "architecture": arch}
					platforms = append(platforms, child)
				}
				root := blob(map[string]any{"schemaVersion": 2, "mediaType": fixtureIndexType, "manifests": platforms}, fixtureIndexType)
				source := "registry.example.invalid/cnb/ubuntu-noble-" + role + ":0.0.238"
				shared.images[role] = source + "@" + root["digest"].(string)
				root["annotations"] = map[string]string{"io.containerd.image.name": source, "org.opencontainers.image.ref.name": source}
				roots = append(roots, root)
				if mode == "aliased-index" {
					phpSource := "registry.example.invalid/cnb/ubuntu-noble-php-" + role + ":0.0.238"
					shared.images["php_"+role] = phpSource + "@" + root["digest"].(string)
					alias := map[string]any{
						"mediaType":   root["mediaType"],
						"digest":      root["digest"],
						"size":        root["size"],
						"annotations": map[string]string{"io.containerd.image.name": phpSource, "org.opencontainers.image.ref.name": phpSource},
					}
					roots = append(roots, alias)
				} else {
					shared.images["php_"+role] = shared.images[role]
				}
			}
			if mode == "drifted-php-digest" {
				shared.images["php_builder"] = "registry.example.invalid/cnb/ubuntu-noble-builder:0.0.238@sha256:" + strings.Repeat("f", 64)
			}
			indexData, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": roots})
			shared.files["index.json"] = indexData
			file := filepath.Join(t.TempDir(), "images.tar.gz")
			if err := os.WriteFile(file, shared.archive(t), 0600); err != nil {
				t.Fatal(err)
			}
			release := &packages.CNBRelease{Images: shared.images, Snapshot: "0123456789abcdef"}
			err := verifyCNBImageArchive(file, release)
			if (err == nil) != (mode != "drifted-php-digest") {
				t.Fatalf("shared noble mode %s: %v", mode, err)
			}
		})
	}
}

func TestVerifyCNBImageArchiveEnforcesImageChildrenDigests(t *testing.T) {
	f := newImageArchiveFixture(t, "schema3")
	file := filepath.Join(t.TempDir(), "images.tar.gz")
	if err := os.WriteFile(file, f.archive(t), 0600); err != nil {
		t.Fatal(err)
	}
	release := &packages.CNBRelease{
		Images:   f.images,
		Snapshot: "0123456789abcdef",
		ImageChildren: map[string]map[string]string{
			"builder": {"amd64": f.children["amd64"]["builder"], "arm64": f.children["arm64"]["builder"]},
			"run":     {"amd64": f.children["amd64"]["run"], "arm64": f.children["arm64"]["run"]},
		},
	}
	if err := verifyCNBImageArchive(file, release); err != nil {
		t.Fatalf("matching image_children rejected: %v", err)
	}
	release.ImageChildren["builder"]["arm64"] = "sha256:" + strings.Repeat("0", 64)
	if err := verifyCNBImageArchive(file, release); err == nil || !strings.Contains(err.Error(), "child digest differs") {
		t.Fatalf("tampered image_children accepted: %v", err)
	}
}
