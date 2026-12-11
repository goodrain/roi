package sourcebuild

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

const releaseOfflineDir = "./offline-packages"
const releaseCTR = "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io"

type releaseImageReference struct {
	Role           string
	Source         string
	Target         string
	Digest         string
	PushToRegistry bool
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

func (s *Service) releasePackageDir() string {
	if s.cnbReleaseDir != "" {
		return s.cnbReleaseDir
	}
	return releaseOfflineDir
}

func (s *Service) loadCNBRelease() error {
	_, err := os.Lstat(filepath.Join(s.releasePackageDir(), "cnb-release.json"))
	if os.IsNotExist(err) {
		return fmt.Errorf("fixed CNB resources require cnb-release.json; run roi download for this platform release: %w", err)
	}
	if err != nil {
		return err
	}
	expected := version.RainbondVersion
	if s.config.Cluster != nil && s.config.Cluster.Rainbond.Version != "" {
		expected = s.config.Cluster.Rainbond.Version
	}
	release, err := packages.LoadCNBRelease(s.releasePackageDir(), expected)
	if err != nil {
		return fmt.Errorf("invalid fixed CNB release (legacy fallback is disabled): %w", err)
	}
	s.cnbRelease = release
	return nil
}

func (s *Service) resolveReleaseAssets() error {
	images, err := s.cnbRelease.ResolveLocalPackage(s.releasePackageDir(), "images", "all")
	if err != nil || images.Architecture != "all" {
		return fmt.Errorf("CNB snapshot requires a complete all-platform images archive")
	}
	if err := s.cnbRelease.VerifyPackage(s.releasePackageDir(), *images); err != nil {
		return fmt.Errorf("verify CNB images package: %w", err)
	}
	architectures := make([]string, 0, len(s.chaosNodesByArch))
	for arch := range s.chaosNodesByArch {
		architectures = append(architectures, arch)
	}
	if err := verifyCNBImageArchiveForArchitectures(filepath.Join(s.releasePackageDir(), images.Name), s.cnbRelease, architectures); err != nil {
		return err
	}
	for arch := range s.chaosNodesByArch {
		p, err := s.cnbRelease.ResolveLocalPackage(s.releasePackageDir(), "dependencies", arch)
		if err != nil {
			return err
		}
		if err := s.cnbRelease.VerifyPackage(s.releasePackageDir(), *p); err != nil {
			return fmt.Errorf("verify CNB %s dependencies: %w", arch, err)
		}
		if err := verifyCNBDependencyArchive(filepath.Join(s.releasePackageDir(), p.Name)); err != nil {
			return err
		}
		if err := validateCNBDependencyInventory(filepath.Join(s.releasePackageDir(), p.Name), s.cnbRelease, arch); err != nil {
			return err
		}
	}
	return nil
}

func verifyCNBDependencyArchive(archivePath string) error {
	if !strings.HasSuffix(archivePath, ".tar.gz") {
		return fmt.Errorf("fixed CNB dependencies must use tar.gz")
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
	members := 0
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		clean := path.Clean(h.Name)
		if path.IsAbs(h.Name) || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(h.Name, "\\") || (h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir) {
			return fmt.Errorf("unsafe CNB dependency archive member")
		}
		if h.Typeflag == tar.TypeReg {
			members++
		}
	}
	// Drain gzip to verify its checksum even if the tar end markers came first.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return fmt.Errorf("invalid CNB dependency gzip checksum: %w", err)
	}
	if members == 0 {
		return fmt.Errorf("CNB dependency archive contains no files")
	}
	return nil
}

var canonicalCNBRolePriority = map[string]int{
	"builder":     0,
	"run":         1,
	"buildkit":    2,
	"php_builder": 3,
	"php_run":     4,
}

func (s *Service) releaseImageReferences() []releaseImageReference {
	roles := make([]string, 0, len(s.cnbRelease.Images))
	for role := range s.cnbRelease.Images {
		roles = append(roles, role)
	}
	sort.Slice(roles, func(i, j int) bool {
		pi, oki := canonicalCNBRolePriority[roles[i]]
		pj, okj := canonicalCNBRolePriority[roles[j]]
		if oki && okj {
			return pi < pj
		}
		if oki != okj {
			return oki
		}
		return roles[i] < roles[j]
	})
	refs := make([]releaseImageReference, 0, len(roles))
	seen := make(map[string]int, len(roles))
	target := s.cnbRegistryTarget()
	prefix := strings.TrimSuffix(target.Domain, "/")
	if target.Namespace != "" {
		prefix += "/" + target.Namespace
	}
	for _, role := range roles {
		parts := strings.SplitN(s.cnbRelease.Images[role], "@", 2)
		short := parts[0][strings.LastIndex(parts[0], "/")+1:]
		targetRef := prefix + "/" + short
		push := role == "builder" || role == "run" || role == "php_builder" || role == "php_run"
		key := targetRef + "@" + parts[1]
		if existingIdx, ok := seen[key]; ok {
			// Under shared-noble, php_builder == builder and php_run == run;
			// deduplicate identical target+digest entries so multi-GB images are
			// verified, tagged, pushed, and remote-checked only once.
			refs[existingIdx].PushToRegistry = refs[existingIdx].PushToRegistry || push
			continue
		}
		seen[key] = len(refs)
		refs = append(refs, releaseImageReference{Role: role, Source: parts[0], Target: targetRef, Digest: parts[1], PushToRegistry: push})
	}
	return refs
}

func (s *Service) transferReleaseArchive(node *v1alpha1.HostConfig, localPath, sha string) (string, error) {
	suffix := ".tar.gz"
	if strings.HasSuffix(localPath, ".tar.zst") {
		suffix = ".tar.zst"
	}
	remote := "/tmp/roi-cnb-" + sha + suffix
	conn, err := s.sshManager.Connect(node)
	if err != nil {
		return "", err
	}
	command := "sha256sum " + shellQuote(remote) + " 2>/dev/null | cut -d ' ' -f1"
	found, _, _ := conn.RunCommand(command)
	if strings.TrimSpace(found) != sha {
		info, err := os.Stat(localPath)
		if err != nil {
			return "", err
		}
		if err := s.uploadWithProgress(node, localPath, remote, info.Size()); err != nil {
			return "", err
		}
		found, _, err = conn.RunCommand(command)
		if err != nil || strings.TrimSpace(found) != sha {
			return "", fmt.Errorf("CNB remote archive SHA256 mismatch on %s", node.Name)
		}
	}
	return remote, nil
}

func (s *Service) releaseTargetDir(arch string) string {
	return "/opt/rainbond/grdata/cnb/releases/" + s.cnbRelease.ManifestSHA256 + "/" + arch
}

func releaseArchiveReader(remote string) string {
	if strings.HasSuffix(remote, ".tar.gz") {
		return "gzip -dc " + shellQuote(remote)
	}
	return "zstd -d -c " + shellQuote(remote)
}

func (s *Service) stageReleaseDependencies(nodes []*v1alpha1.HostConfig) error {
	for _, node := range nodes {
		arch, err := s.architectureForChaosNode(node)
		if err != nil {
			return err
		}
		pkg, err := s.cnbRelease.ResolveLocalPackage(s.releasePackageDir(), "dependencies", arch)
		if err != nil {
			return err
		}
		if err := s.cnbRelease.VerifyPackage(s.releasePackageDir(), *pkg); err != nil {
			return err
		}
		local := filepath.Join(s.releasePackageDir(), pkg.Name)
		if err := verifyCNBDependencyArchive(local); err != nil {
			return err
		}
		if err := validateCNBDependencyInventory(local, s.cnbRelease, arch); err != nil {
			return err
		}
		remote, err := s.transferReleaseArchive(node, local, pkg.SHA256)
		if err != nil {
			return err
		}
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return err
		}
		dir := s.releaseTargetDir(arch)
		pipeline := buildReleaseExtractionCommand(remote, dir, pkg.SHA256)
		if _, _, err := conn.RunCommand("bash -o pipefail -c " + shellQuote(pipeline)); err != nil {
			return fmt.Errorf("extract fixed CNB dependencies on %s: %w", node.Name, err)
		}
		conn.RunCommand("rm -f " + shellQuote(remote))
	}
	return nil
}

func buildReleaseExtractionCommand(remote, dir, sha string) string {
	parentDir := path.Dir(dir)
	// Repeated installs reuse the immutable verified directory. Never
	// delete an active release tree while builds may still read it.
	marker := path.Join(dir, ".roi-package-sha256")
	return "if test -f " + shellQuote(marker) + " && test \"$(cat " + shellQuote(marker) + ")\" = " + shellQuote(sha) + "; then exit 0; fi; " +
		"test ! -e " + shellQuote(dir) + " && test ! -L " + shellQuote(dir) +
		" && mkdir -p " + shellQuote(parentDir) + " && test ! -L " + shellQuote(parentDir) +
		" && stage=$(mktemp -d " + shellQuote(parentDir+"/.roi-cnb-stage.XXXXXXXX") + ") && trap 'rm -rf -- \"$stage\"' EXIT && " +
		releaseArchiveReader(remote) + " | tar --no-same-owner --no-same-permissions -xf - -C \"$stage\" && " +
		"printf '%s' " + shellQuote(sha) + " > \"$stage/.roi-package-sha256\" && mv -- \"$stage\" " + shellQuote(dir)
}

func imageDigestOnNode(conn scope.SSHConnection, ref string) (string, error) {
	command := releaseCTR + " images ls " + shellQuote("name=="+ref) + " | awk 'NR == 2 {print $3}'"
	stdout, _, err := conn.RunCommand(command)
	return strings.TrimSpace(stdout), err
}

func (s *Service) loadReleaseImages(nodes []*v1alpha1.HostConfig) error {
	pkg, err := s.cnbRelease.ResolveLocalPackage(s.releasePackageDir(), "images", "all")
	if err != nil {
		return err
	}
	if err := s.cnbRelease.VerifyPackage(s.releasePackageDir(), *pkg); err != nil {
		return err
	}
	architectures := make([]string, 0, len(nodes))
	for _, node := range nodes {
		arch, err := s.architectureForChaosNode(node)
		if err != nil {
			return err
		}
		architectures = append(architectures, arch)
	}
	if err := verifyCNBImageArchiveForArchitectures(filepath.Join(s.releasePackageDir(), pkg.Name), s.cnbRelease, architectures); err != nil {
		return err
	}
	references := s.releaseImageReferences()
	for _, node := range nodes {
		remote, err := s.transferReleaseArchive(node, filepath.Join(s.releasePackageDir(), pkg.Name), pkg.SHA256)
		if err != nil {
			return err
		}
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return err
		}
		pipeline := releaseArchiveReader(remote) + " | " + releaseCTR + " images import --all-platforms --no-unpack -"
		if _, _, err := conn.RunCommand("bash -o pipefail -c " + shellQuote(pipeline)); err != nil {
			return fmt.Errorf("import fixed all-platform CNB images on %s: %w", node.Name, err)
		}
		for _, ref := range references {
			digest, err := imageDigestOnNode(conn, ref.Source)
			if err != nil || digest != ref.Digest {
				return fmt.Errorf("CNB %s index digest mismatch on %s", ref.Role, node.Name)
			}
			for _, alias := range releaseImageAliases(ref) {
				if _, _, err := conn.RunCommand(releaseCTR + " images tag --force " + shellQuote(ref.Source) + " " + shellQuote(alias)); err != nil {
					return fmt.Errorf("tag fixed CNB %s image on %s: %w", ref.Role, node.Name, err)
				}
			}
		}
		conn.RunCommand("rm -f " + shellQuote(remote))
	}
	// Publish both complete original Builder/Run indices. No config, manifest or
	// layer is rewritten, and each remote index must retain the original digest.
	first, err := s.sshManager.Connect(nodes[0])
	if err != nil {
		return err
	}
	target := s.cnbRegistryTarget()
	for _, ref := range references {
		if !ref.PushToRegistry {
			continue
		}
		command := releaseCTR + " images push " + ctrRegistryFlags(target) + "--user " + shellQuote(target.Username+":"+target.Password) + " " + shellQuote(ref.Target)
		if _, _, err := first.RunCommand(command); err != nil {
			return fmt.Errorf("publish fixed CNB %s image: %w", ref.Role, err)
		}
		// content fetch always resolves the remote tag through containerd's
		// registry authorizer (including Bearer challenges) and verifies every
		// platform manifest/blob is reachable from the remote registry.
		if _, _, err := first.RunCommand(releaseRegistryFetchCommand(ref, target)); err != nil {
			return fmt.Errorf("verify published CNB %s image: %w", ref.Role, err)
		}
		// Verify the actual remote manifest bytes directly via fetch-object
		// rather than reading local `ctr images ls` (which reflects the pre-push tag).
		digest, err := remoteImageDigestOnNode(first, ref, target)
		if err != nil || digest != ref.Digest {
			return fmt.Errorf("published CNB %s index digest mismatch", ref.Role)
		}
	}
	return nil
}

func releaseRegistryFetchCommand(ref releaseImageReference, target cnbRegistryTarget) string {
	return releaseCTR + " content fetch --all-platforms " + ctrRegistryFlags(target) + "--user " + shellQuote(target.Username+":"+target.Password) + " " + shellQuote(ref.Target)
}

func releaseRegistryDigestCommand(ref releaseImageReference, target cnbRegistryTarget) string {
	pipeline := releaseCTR + " content fetch-object " + ctrRegistryFlags(target) + "--user " + shellQuote(target.Username+":"+target.Password) + " " + shellQuote(ref.Target) + " | sha256sum | cut -d ' ' -f1"
	return "bash -o pipefail -c " + shellQuote(pipeline)
}

func remoteImageDigestOnNode(conn scope.SSHConnection, ref releaseImageReference, target cnbRegistryTarget) (string, error) {
	stdout, _, err := conn.RunCommand(releaseRegistryDigestCommand(ref, target))
	if err != nil {
		return "", err
	}
	sum := strings.TrimSpace(stdout)
	if len(sum) != 64 || strings.Trim(sum, "0123456789abcdef") != "" {
		return "", fmt.Errorf("invalid remote digest output for %s", ref.Role)
	}
	return "sha256:" + sum, nil
}

func releaseImageAliases(ref releaseImageReference) []string {
	repository := ref.Target[:strings.LastIndex(ref.Target, ":")]
	return []string{ref.Target, ref.Target + "@" + ref.Digest, repository + "@" + ref.Digest}
}

func (s *Service) activateReleaseDependencies(nodes []*v1alpha1.HostConfig) error {
	// Activation happens only after all nodes imported images and both run-image
	// indices were published and verified. A failed preparation never switches it.
	for _, node := range nodes {
		arch, err := s.architectureForChaosNode(node)
		if err != nil {
			return err
		}
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return err
		}
		dir := s.releaseTargetDir(arch)
		mirror := "file://../../../../grdata/cnb/releases/" + s.cnbRelease.ManifestSHA256 + "/" + arch
		command := "test -d " + shellQuote(dir) + " && printf '%s' " + shellQuote(mirror) + " > /opt/rainbond/grdata/cnb/BP_DEPENDENCY_MIRROR.new && mv /opt/rainbond/grdata/cnb/BP_DEPENDENCY_MIRROR.new /opt/rainbond/grdata/cnb/BP_DEPENDENCY_MIRROR"
		if _, _, err := conn.RunCommand(command); err != nil {
			return fmt.Errorf("activate CNB dependencies on %s: %w", node.Name, err)
		}
		logger.Log.Infof("CNB release %s activated on %s (%s)", s.cnbRelease.Release, node.Name, arch)
	}
	return nil
}

func (s *Service) installCNBRelease(nodes []*v1alpha1.HostConfig) error {
	if len(nodes) == 0 {
		return fmt.Errorf("no chaos nodes for CNB snapshot install")
	}
	if err := s.stageReleaseDependencies(nodes); err != nil {
		return err
	}
	if err := s.loadReleaseImages(nodes); err != nil {
		return err
	}
	if err := s.activateReleaseDependencies(nodes); err != nil {
		return err
	}
	if err := s.checker.RestartAPIForCNB(s.cnbRelease.ManifestSHA256); err != nil {
		return err
	}
	logger.Log.Infof("CNB release %s prepared and API restarted", s.cnbRelease.Release)
	return nil
}
