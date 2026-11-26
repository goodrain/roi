package sourcebuild

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestCheckChaosNodePrerequisitesReturnsErrorWhenZstdMissing(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	manager.connections["chaos-1"].results["command -v zstd >/dev/null 2>&1"] = commandResult{
		err: fmt.Errorf("exit status 1"),
	}

	err := service.checkChaosNodePrerequisites(chaosNodes)
	if err == nil {
		t.Fatal("checkChaosNodePrerequisites() error = nil, want zstd prerequisite error")
	}
	if !strings.Contains(err.Error(), "chaos-1") || !strings.Contains(err.Error(), "zstd") {
		t.Fatalf("checkChaosNodePrerequisites() error = %q, want node name and zstd hint", err)
	}
}

func TestSetupCNBExtractsPackageUsingZstdPipeline(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)

	tempDir := t.TempDir()
	offlineDir := filepath.Join(tempDir, "offline-packages")
	if err := os.MkdirAll(offlineDir, 0755); err != nil {
		t.Fatalf("mkdir offline-packages: %v", err)
	}
	packagePath := filepath.Join(offlineDir, "cnb-packages-amd64.tar.zst")
	if err := os.WriteFile(packagePath, []byte("fixture"), 0644); err != nil {
		t.Fatalf("write cnb package: %v", err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() {
		if chdirErr := os.Chdir(wd); chdirErr != nil {
			t.Fatalf("restore cwd: %v", chdirErr)
		}
	})
	if err := os.Chdir(tempDir); err != nil {
		t.Fatalf("Chdir(%s): %v", tempDir, err)
	}

	conn := manager.connections["chaos-1"]
	conn.results["cat /opt/rainbond/grdata/cnb/BP_DEPENDENCY_MIRROR 2>/dev/null"] = commandResult{}
	conn.results["stat -c %s /tmp/cnb-packages.tar.zst 2>/dev/null || echo 0"] = commandResult{stdout: "0\n"}

	if err := service.setupCNB(chaosNodes); err != nil {
		t.Fatalf("setupCNB() error = %v", err)
	}

	wantCmd := "mkdir -p /opt/rainbond/grdata/cnb && zstd -d -c /tmp/cnb-packages.tar.zst | tar -xf - -C /opt/rainbond/grdata/cnb"
	if !containsCommand(conn.commands, wantCmd) {
		t.Fatalf("setupCNB() commands = %v, want %q", conn.commands, wantCmd)
	}
}

func TestLoadCNBImagesImportsWithoutUnpack(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	conn := manager.connections["chaos-1"]

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	for _, want := range []string{
		"dd if=/tmp/cnb-images.tar.zst bs=1M status=progress",
		"/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images import --no-unpack -",
	} {
		if !containsCommandSubstring(conn.commands, want) {
			t.Fatalf("loadCNBImages() commands = %v, want substring %q", conn.commands, want)
		}
	}
}

func TestUploadWithProgressRendersCompletionForPackageTransfer(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	var output bytes.Buffer
	service.progressOutput = &output
	localPath := filepath.Join(t.TempDir(), "cnb-packages-amd64.tar.zst")
	payload := bytes.Repeat([]byte("x"), 1024)
	if err := os.WriteFile(localPath, payload, 0644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	if err := service.uploadWithProgress(chaosNodes[0], localPath, "/tmp/cnb-packages.tar.zst", int64(len(payload))); err != nil {
		t.Fatalf("uploadWithProgress() error = %v", err)
	}

	got := output.String()
	for _, want := range []string{"Uploading cnb-packages-amd64.tar.zst to chaos-1", "100.0%"} {
		if !strings.Contains(got, want) {
			t.Fatalf("progress output = %q, want %q", got, want)
		}
	}
	if len(manager.connections["chaos-1"].uploads) != 1 {
		t.Fatalf("uploads = %v, want one package transfer", manager.connections["chaos-1"].uploads)
	}
}

func TestProgressUploadCommandReportsRemoteBytes(t *testing.T) {
	t.Parallel()

	got := buildProgressUploadCommand("/tmp/cnb-images-multiarch.tar.zst")
	for _, want := range []string{
		"bash -o pipefail -c",
		"dd of=",
		"cnb-images-multiarch.tar.zst",
		"bs=1M status=progress",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("buildProgressUploadCommand() = %q, want %q", got, want)
		}
	}
	for _, unwanted := range []string{">(tr ", "sed -u", "__ROI_BYTE_PROGRESS__"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("buildProgressUploadCommand() = %q, must not contain buffered progress filter %q", got, unwanted)
		}
	}
}

func TestCNBImportCommandStreamsRawDDProgress(t *testing.T) {
	t.Parallel()

	got := buildCNBImportCommand(
		"/tmp/cnb-images.tar.zst",
		"/var/lib/rancher/rke2/bin/ctr",
		"/run/k3s/containerd/containerd.sock",
		"--no-unpack",
	)
	if !strings.Contains(got, "dd if=/tmp/cnb-images.tar.zst bs=1M status=progress") {
		t.Fatalf("buildCNBImportCommand() = %q, want dd byte progress", got)
	}
	for _, unwanted := range []string{">(tr ", "sed -u", "__ROI_BYTE_PROGRESS__"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("buildCNBImportCommand() = %q, must not contain buffered progress filter %q", got, unwanted)
		}
	}
}

func TestUploadWithProgressStopsWithoutCompletionOnFailure(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	var output bytes.Buffer
	service.progressOutput = &output
	localPath := filepath.Join(t.TempDir(), "cnb-images-amd64.tar.zst")
	if err := os.WriteFile(localPath, []byte("fixture"), 0644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	manager.connections["chaos-1"].uploadErr = fmt.Errorf("network interrupted")

	err := service.uploadWithProgress(chaosNodes[0], localPath, "/tmp/cnb-images.tar.zst", 7)
	if err == nil || !strings.Contains(err.Error(), "network interrupted") {
		t.Fatalf("uploadWithProgress() error = %v, want network failure", err)
	}
	if got := output.String(); strings.Contains(got, "100.0%") {
		t.Fatalf("progress output = %q, failed upload must not show completion", got)
	}
}

func TestLoadCNBImagesRendersImportByteProgress(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	var output bytes.Buffer
	service.progressOutput = &output
	conn := manager.connections["chaos-1"]
	sizeCmd := "stat -c %s /tmp/cnb-images.tar.zst 2>/dev/null || echo 0"
	conn.results[sizeCmd] = commandResult{stdout: "1048576\n"}
	importCmd := buildCNBImportCommand(
		"/tmp/cnb-images.tar.zst",
		"/var/lib/rancher/rke2/bin/ctr",
		"/run/k3s/containerd/containerd.sock",
		"--no-unpack",
	)
	conn.results[importCmd] = commandResult{
		stderr: "1048576 bytes copied, 1 s\r",
	}

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	got := output.String()
	for _, want := range []string{"Importing CNB images on chaos-1", "100.0%", "1.0 MB/1.0 MB"} {
		if !strings.Contains(got, want) {
			t.Fatalf("progress output = %q, want %q", got, want)
		}
	}
}

func TestDistributeCNBImagesUploadsOnlyToNodesMissingExpectedImages(t *testing.T) {
	logger.InitForTest()
	service, _, manager := newMultiArchTestService(t, true)
	service.cnbImagePackageMultiArch = true
	service.cnbImagePackagePath = filepath.Join(t.TempDir(), "cnb-images-multiarch.tar.zst")
	if err := os.WriteFile(service.cnbImagePackagePath, []byte("fixture"), 0644); err != nil {
		t.Fatalf("write image package fixture: %v", err)
	}

	markCNBImagesPresent(manager.connections["chaos-amd"], packages.GetCNBImages("all"))

	if err := service.distributeCNBImages(service.config.Cluster.GetChaosHosts()); err != nil {
		t.Fatalf("distributeCNBImages() error = %v", err)
	}
	if got := manager.connections["chaos-amd"].uploads; len(got) != 0 {
		t.Fatalf("ready node uploads = %v, want none", got)
	}
	if got := manager.connections["chaos-arm"].uploads; len(got) != 1 {
		t.Fatalf("missing node uploads = %v, want one", got)
	}
}

func TestDistributeCNBImagesSingleArchSkipsLoadedNode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()
	service, chaosNodes, manager := newTestService(t)
	service.cnbImagePackagePath = filepath.Join(t.TempDir(), "cnb-images-amd64.tar.zst")
	if err := os.WriteFile(service.cnbImagePackagePath, []byte("fixture"), 0644); err != nil {
		t.Fatalf("write image package fixture: %v", err)
	}
	markCNBImagesPresent(manager.connections["chaos-1"], packages.GetCNBImages("amd64"))

	if err := service.distributeCNBImages(chaosNodes); err != nil {
		t.Fatalf("distributeCNBImages() error = %v", err)
	}
	if got := manager.connections["chaos-1"].uploads; len(got) != 0 {
		t.Fatalf("ready node uploads = %v, want none", got)
	}
}

func TestDistributeCNBImagesReusesCompleteRemoteArchive(t *testing.T) {
	t.Parallel()
	logger.InitForTest()
	service, chaosNodes, manager := newTestService(t)
	service.cnbImagePackagePath = filepath.Join(t.TempDir(), "cnb-images-amd64.tar.zst")
	payload := []byte("fixture")
	if err := os.WriteFile(service.cnbImagePackagePath, payload, 0644); err != nil {
		t.Fatalf("write image package fixture: %v", err)
	}
	manager.connections["chaos-1"].results["stat -c %s /tmp/cnb-images.tar.zst 2>/dev/null || echo 0"] = commandResult{
		stdout: fmt.Sprintf("%d\n", len(payload)),
	}

	if err := service.distributeCNBImages(chaosNodes); err != nil {
		t.Fatalf("distributeCNBImages() error = %v", err)
	}
	if got := manager.connections["chaos-1"].uploads; len(got) != 0 {
		t.Fatalf("uploads = %v, complete remote archive must be reused", got)
	}
}

func TestLoadCNBImagesMultiArchSkipsCompletedReconciliation(t *testing.T) {
	logger.InitForTest()
	service, chaosNodes, manager := newMultiArchTestService(t, true)
	service.cnbImagePackageMultiArch = true
	for _, node := range []string{"chaos-amd", "chaos-arm"} {
		markCNBImagesPresent(manager.connections[node], packages.GetCNBImages("all"))
	}

	publisher := manager.connections["chaos-amd"]
	for _, image := range []string{"ubuntu-noble-run:0.0.73", "run-jammy-full:0.1.141"} {
		check := "curl -s -o /dev/null -w '%{http_code}' --user admin:admin1234 http://goodrain.me/v2/" +
			strings.ReplaceAll(image, ":", "/manifests/") + " 2>/dev/null"
		publisher.results[check] = commandResult{stdout: "200\n"}
	}

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}
	for _, node := range []string{"chaos-amd", "chaos-arm"} {
		if containsCommandSubstring(manager.connections[node].commands, "images import") {
			t.Fatalf("%s commands = %v, completed node must not import again", node, manager.connections[node].commands)
		}
	}
	if containsCommandSubstring(publisher.commands, "images push") {
		t.Fatalf("publisher commands = %v, completed multiarch setup must not push again", publisher.commands)
	}
}

func TestLoadCNBImagesTagsBuilderLocallyAndPushesRunToExternalRegistry(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	service.config.Cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "registry.example.com:5000",
		Namespace: "rainbond",
		Username:  "registry-user",
		Password:  "registry-pass",
		Scheme:    "http",
	}
	conn := manager.connections["chaos-1"]

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	wantCheck := "curl -s -o /dev/null -w '%{http_code}' --user registry-user:registry-pass http://registry.example.com:5000/v2/rainbond/ubuntu-noble-run/manifests/0.0.73 2>/dev/null"
	if !containsCommand(conn.commands, wantCheck) {
		t.Fatalf("loadCNBImages() commands = %v, want registry check %q", conn.commands, wantCheck)
	}

	wantTag := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images tag registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1 registry.example.com:5000/rainbond/ubuntu-noble-builder:0.0.98-security.1"
	if !containsCommand(conn.commands, wantTag) {
		t.Fatalf("loadCNBImages() commands = %v, want tag %q", conn.commands, wantTag)
	}

	wantPush := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images push --plain-http --user registry-user:registry-pass registry.example.com:5000/rainbond/ubuntu-noble-run:0.0.73 2>&1"
	if !containsCommand(conn.commands, wantPush) {
		t.Fatalf("loadCNBImages() commands = %v, want push %q", conn.commands, wantPush)
	}
	if containsCommandSubstring(conn.commands, "images push --plain-http --user registry-user:registry-pass registry.example.com:5000/rainbond/ubuntu-noble-builder:0.0.98-security.1") {
		t.Fatalf("loadCNBImages() commands = %v, builder image must remain local", conn.commands)
	}
}

func TestLoadCNBImagesTagsBuilderOnEveryChaosNode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, _, manager := newTestService(t)
	service.config.Cluster.Hosts = append(service.config.Cluster.Hosts, v1alpha1.HostConfig{
		Name:            "chaos-2",
		Address:         "10.0.0.11",
		InternalAddress: "10.0.0.11",
	})
	service.config.Cluster.RoleGroups.RbdChaos = append(service.config.Cluster.RoleGroups.RbdChaos, "chaos-2")
	manager.connections["chaos-2"] = newFakeSSHConnection()

	if err := service.loadCNBImages(service.config.Cluster.GetChaosHosts()); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	wantTag := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images tag registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1 goodrain.me/ubuntu-noble-builder:0.0.98-security.1"
	for _, node := range []string{"chaos-1", "chaos-2"} {
		if !containsCommand(manager.connections[node].commands, wantTag) {
			t.Fatalf("%s commands = %v, want local builder tag %q", node, manager.connections[node].commands, wantTag)
		}
	}
}

func TestLoadCNBImagesTagsBuilderWhenImportedSourcesAlreadyExist(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	conn := manager.connections["chaos-1"]
	for _, image := range packages.GetCNBImages("amd64") {
		checkCmd := fmt.Sprintf("/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images ls -q name==%s 2>/dev/null | head -1", image)
		conn.results[checkCmd] = commandResult{stdout: image + "\n"}
	}

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	if containsCommandSubstring(conn.commands, "images import") {
		t.Fatalf("loadCNBImages() commands = %v, import should be skipped", conn.commands)
	}
	wantTag := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images tag registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1 goodrain.me/ubuntu-noble-builder:0.0.98-security.1"
	if !containsCommand(conn.commands, wantTag) {
		t.Fatalf("loadCNBImages() commands = %v, want local builder tag %q", conn.commands, wantTag)
	}
}

func TestLoadCNBImagesReportsLocalBuilderTagFailure(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	conn := manager.connections["chaos-1"]
	tagCmd := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images tag registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1 goodrain.me/ubuntu-noble-builder:0.0.98-security.1"
	conn.results[tagCmd] = commandResult{
		stderr: "local tag failed",
		err:    fmt.Errorf("exit status 1"),
	}

	err := service.loadCNBImages(chaosNodes)
	if err == nil {
		t.Fatal("loadCNBImages() error = nil, want local builder tag failure")
	}
	for _, want := range []string{"failed to tag CNB builder image", "chaos-1", "ubuntu-noble-builder", "local tag failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("loadCNBImages() error = %q, want %q", err, want)
		}
	}
	if containsCommandSubstring(conn.commands, "images push") {
		t.Fatalf("loadCNBImages() commands = %v, push must not run after local builder tag failure", conn.commands)
	}
}

func TestDetectChaosArchitecturesRequiresMultiArchBeforeUpload(t *testing.T) {
	logger.InitForTest()
	service, chaosNodes, manager := newMultiArchTestService(t, false)

	err := service.detectChaosArchitectures(chaosNodes)
	if err == nil || !strings.Contains(err.Error(), "--multiarch") {
		t.Fatalf("detectChaosArchitectures() error = %v, want --multiarch hint", err)
	}
	for _, want := range []string{"amd64: [chaos-amd]", "arm64: [chaos-arm]", "roi addon sourcebuild --multiarch"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("detectChaosArchitectures() error = %q, want %q", err, want)
		}
	}
	for name, conn := range manager.connections {
		if len(conn.uploads) != 0 {
			t.Fatalf("node %s uploads = %v, want validation before upload", name, conn.uploads)
		}
	}
}

func TestDetectChaosArchitecturesReportsExplicitArchMismatch(t *testing.T) {
	logger.InitForTest()
	service, chaosNodes, _ := newMultiArchTestService(t, false)
	service.config.Arch = "arm64"

	err := service.detectChaosArchitectures(chaosNodes[:1])
	if err == nil {
		t.Fatal("detectChaosArchitectures() error = nil, want explicit architecture mismatch")
	}
	for _, want := range []string{"--arch arm64", "amd64: [chaos-amd]", "roi addon sourcebuild --arch amd64"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("detectChaosArchitectures() error = %q, want %q", err, want)
		}
	}
}

func TestDetectChaosArchitecturesGroupsNodesInMultiArchMode(t *testing.T) {
	logger.InitForTest()
	service, chaosNodes, _ := newMultiArchTestService(t, true)

	if err := service.detectChaosArchitectures(chaosNodes); err != nil {
		t.Fatalf("detectChaosArchitectures() error = %v", err)
	}
	if got := len(service.chaosNodesByArch["amd64"]); got != 1 {
		t.Fatalf("amd64 nodes = %d, want 1", got)
	}
	if got := len(service.chaosNodesByArch["arm64"]); got != 1 {
		t.Fatalf("arm64 nodes = %d, want 1", got)
	}
}

func TestSetupCNBMultiArchUsesNativeDependencyAndWritesMarker(t *testing.T) {
	logger.InitForTest()
	service, chaosNodes, manager := newMultiArchTestService(t, true)
	if err := service.detectChaosArchitectures(chaosNodes); err != nil {
		t.Fatalf("detectChaosArchitectures() error = %v", err)
	}

	tempDir := t.TempDir()
	for _, arch := range []string{"amd64", "arm64"} {
		path := filepath.Join(tempDir, "cnb-packages-"+arch+".tar.zst")
		if err := os.WriteFile(path, []byte(arch), 0644); err != nil {
			t.Fatalf("write %s fixture: %v", arch, err)
		}
		service.cnbPackagePaths[arch] = path
	}

	if err := service.setupCNB(chaosNodes); err != nil {
		t.Fatalf("setupCNB() error = %v", err)
	}
	for _, tc := range []struct {
		node string
		arch string
	}{
		{node: "chaos-amd", arch: "amd64"},
		{node: "chaos-arm", arch: "arm64"},
	} {
		conn := manager.connections[tc.node]
		if len(conn.uploads) != 1 || !strings.Contains(conn.uploads[0][0], "cnb-packages-"+tc.arch+".tar.zst") {
			t.Fatalf("%s uploads = %v, want %s dependency", tc.node, conn.uploads, tc.arch)
		}
		marker := "echo -n '" + tc.arch + "' > /opt/rainbond/grdata/cnb/.roi-cnb-arch"
		if !containsCommand(conn.commands, marker) {
			t.Fatalf("%s commands = %v, want marker %q", tc.node, conn.commands, marker)
		}
	}
}

func TestLoadCNBImagesMultiArchTagsBuildersLocallyAndAlwaysPushesRuns(t *testing.T) {
	logger.InitForTest()
	service, chaosNodes, manager := newMultiArchTestService(t, true)
	service.cnbImagePackageMultiArch = true
	service.config.Cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:  true,
		Domain:   "registry.example.invalid",
		Username: "test-user",
		Scheme:   "http",
	}

	publisher := manager.connections["chaos-amd"]
	registryCheck := "curl -s -o /dev/null -w '%{http_code}' --user test-user: http://registry.example.invalid/v2/ubuntu-noble-run/manifests/0.0.73 2>/dev/null"
	publisher.results[registryCheck] = commandResult{stdout: "200\n"}

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}
	for _, node := range []string{"chaos-amd", "chaos-arm"} {
		commands := manager.connections[node].commands
		if !containsCommandSubstring(commands, "dd if=/tmp/cnb-images-multiarch.tar.zst bs=1M status=progress") {
			t.Fatalf("%s commands = %v, want byte progress for image import", node, commands)
		}
		if !containsCommandSubstring(commands, "images import --all-platforms --no-unpack -") {
			t.Fatalf("%s commands = %v, want full-platform import", node, commands)
		}
		if !containsCommandSubstring(commands, "images tag registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98-security.1 registry.example.invalid/ubuntu-noble-builder:0.0.98-security.1") {
			t.Fatalf("%s commands = %v, want local multiarch builder tag", node, commands)
		}
	}
	if !containsCommandSubstring(publisher.commands, "images push --plain-http --user test-user: registry.example.invalid/ubuntu-noble-run:0.0.73") {
		t.Fatalf("publisher commands = %v, want run push despite registry HTTP 200", publisher.commands)
	}
	if containsCommandSubstring(publisher.commands, "images push --plain-http --user test-user: registry.example.invalid/ubuntu-noble-builder:0.0.98-security.1") {
		t.Fatalf("publisher commands = %v, builder image must remain local", publisher.commands)
	}
	for _, cmd := range publisher.commands {
		if strings.Contains(cmd, "images push") && strings.Contains(cmd, "--platform") {
			t.Fatalf("push command %q must not select a single platform", cmd)
		}
	}
}

func newTestService(t *testing.T) (*Service, []*v1alpha1.HostConfig, *fakeSSHManager) {
	t.Helper()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "chaos-1",
				Address:         "10.0.0.10",
				InternalAddress: "10.0.0.10",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			RbdChaos: []string{"chaos-1"},
		},
	}

	service := NewService(&Config{
		Cluster: cluster,
		Arch:    "amd64",
	})
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"chaos-1": newFakeSSHConnection(),
		},
	}
	service.sshManager = manager

	return service, cluster.GetChaosHosts(), manager
}

func newMultiArchTestService(t *testing.T, multiArch bool) (*Service, []*v1alpha1.HostConfig, *fakeSSHManager) {
	t.Helper()
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "chaos-amd", Address: "10.0.0.10", InternalAddress: "10.0.0.10"},
			{Name: "chaos-arm", Address: "10.0.0.11", InternalAddress: "10.0.0.11"},
		},
		RoleGroups: v1alpha1.RoleGroups{RbdChaos: []string{"chaos-amd", "chaos-arm"}},
	}
	service := NewService(&Config{Cluster: cluster, MultiArch: multiArch})
	manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
		"chaos-amd": newFakeSSHConnection(),
		"chaos-arm": newFakeSSHConnection(),
	}}
	manager.connections["chaos-amd"].results["uname -m"] = commandResult{stdout: "x86_64\n"}
	manager.connections["chaos-arm"].results["uname -m"] = commandResult{stdout: "aarch64\n"}
	service.sshManager = manager
	return service, cluster.GetChaosHosts(), manager
}

func containsCommand(commands []string, target string) bool {
	for _, cmd := range commands {
		if cmd == target {
			return true
		}
	}
	return false
}

func containsCommandSubstring(commands []string, target string) bool {
	for _, cmd := range commands {
		if strings.Contains(cmd, target) {
			return true
		}
	}
	return false
}

func markCNBImagesPresent(conn *fakeSSHConnection, images []string) {
	for _, image := range images {
		check := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images ls -q name==" + image + " 2>/dev/null | head -1"
		conn.results[check] = commandResult{stdout: image + "\n"}
	}
}

type fakeSSHManager struct {
	connections map[string]*fakeSSHConnection
}

func (m *fakeSSHManager) Connect(host *v1alpha1.HostConfig) (scope.SSHConnection, error) {
	conn, ok := m.connections[host.Name]
	if !ok {
		return nil, fmt.Errorf("unexpected host: %s", host.Name)
	}
	return conn, nil
}

func (m *fakeSSHManager) Close() error {
	return nil
}

type fakeSSHConnection struct {
	commands  []string
	uploads   [][2]string
	results   map[string]commandResult
	uploadErr error
}

type commandResult struct {
	stdout string
	stderr string
	err    error
}

func newFakeSSHConnection() *fakeSSHConnection {
	return &fakeSSHConnection{
		results: make(map[string]commandResult),
	}
}

func (c *fakeSSHConnection) RunCommand(cmd string) (stdout, stderr string, err error) {
	c.commands = append(c.commands, cmd)
	if result, ok := c.results[cmd]; ok {
		return result.stdout, result.stderr, result.err
	}
	return "", "", nil
}

func (c *fakeSSHConnection) RunCommandStream(cmd string, stdout, stderr io.Writer) error {
	c.commands = append(c.commands, cmd)
	if result, ok := c.results[cmd]; ok {
		if result.stdout != "" && stdout != nil {
			_, _ = io.WriteString(stdout, result.stdout)
		}
		if result.stderr != "" && stderr != nil {
			_, _ = io.WriteString(stderr, result.stderr)
		}
		return result.err
	}
	return nil
}

func (c *fakeSSHConnection) RunScript(script string) (stdout, stderr string, err error) {
	c.commands = append(c.commands, script)
	return "", "", nil
}

func (c *fakeSSHConnection) Upload(localPath, remotePath string) error {
	c.uploads = append(c.uploads, [2]string{localPath, remotePath})
	return c.uploadErr
}

func (c *fakeSSHConnection) Download(remotePath, localPath string) error {
	return nil
}

func (c *fakeSSHConnection) Close() error {
	return nil
}

func (c *fakeSSHConnection) IsAlive() bool {
	return true
}

// Uploads must use the connection's authenticated stdin path, including sudo.
type authenticatedUploadConnection struct {
	command  string
	received []byte
	err      error
}

func (c *authenticatedUploadConnection) RunCommandWithInput(cmd string, input io.Reader, stdout, stderr io.Writer) error {
	c.command = cmd
	c.received, _ = io.ReadAll(input)
	io.WriteString(stderr, "1048576 bytes copied, 1 s, 1 MB/s\n")
	return c.err
}

func TestRemoteUploadUsesAuthenticatedInput(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "archive")
			payload := bytes.Repeat([]byte{0, 255, 13, 10, 39}, 2000)
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			var output bytes.Buffer
			progress := newByteProgress("upload", int64(len(payload)), &output)
			progress.Start()
			defer progress.Abort()
			connection := &authenticatedUploadConnection{}
			if failure {
				connection.err = fmt.Errorf("sudo elevation failed")
			}
			err = (&Service{}).remoteUploadWithProgress(connection, file, "/tmp/archive ' $HOME", progress)
			if (err != nil) != failure {
				t.Fatalf("unexpected upload error: %v", err)
			}
			if !bytes.Equal(connection.received, payload) {
				t.Fatal("upload data changed")
			}
			if !strings.Contains(connection.command, "dd of=") {
				t.Fatal("missing streaming upload")
			}
		})
	}
}

func TestProgressUploadCommandPreservesLiteralDestination(t *testing.T) {
	directory := t.TempDir()
	dd := filepath.Join(directory, "dd")
	if err := os.WriteFile(dd, []byte("#!/bin/bash\nprintf '%s' \"$1\"\ncat >/dev/null\n"), 0700); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(directory, "archive ' $HOME `id` $(id)")
	command := exec.Command("bash", "-c", buildProgressUploadCommand(destination))
	command.Env = append(os.Environ(), "PATH="+directory+":"+os.Getenv("PATH"))
	data, err := command.Output()
	if err != nil || string(data) != "of="+destination {
		t.Fatalf("destination expanded by shell: %q, %v", data, err)
	}
}
