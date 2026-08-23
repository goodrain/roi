package rke2

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

func TestNewServiceDefaultsOnlineBootstrapDirToOfflinePackages(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{}
	cluster.ApplyDefaults()

	service := NewService(cluster, "online")

	if got, want := service.onlineBootstrapDir, "./offline-packages"; got != want {
		t.Fatalf("onlineBootstrapDir = %q, want %q", got, want)
	}
}

func TestNewServiceConfiguresHTTPExternalRegistryForContainerd(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Registry: v1alpha1.RegistryConfig{
			External: v1alpha1.ExternalRegistryConfig{
				Enabled:   true,
				Domain:    "registry.example.com",
				Namespace: "rainbond",
				Username:  "rainbond",
				Password:  "secret",
				Scheme:    "http",
			},
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	cfg := service.installer.registryConfig

	mirror, ok := cfg.Mirrors["registry.example.com"]
	if !ok {
		t.Fatalf("registry mirror missing for external registry: %#v", cfg.Mirrors)
	}
	if got, want := mirror.Endpoint, []string{"http://registry.example.com"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("external registry endpoint = %#v, want %#v", got, want)
	}

	config, ok := cfg.Configs["registry.example.com"]
	if !ok {
		t.Fatalf("registry config missing for external registry: %#v", cfg.Configs)
	}
	if config.Auth == nil || config.Auth.Username != "rainbond" || config.Auth.Password != "secret" {
		t.Fatalf("external registry auth = %#v, want username/password", config.Auth)
	}
	if config.TLS != nil {
		t.Fatalf("external HTTP registry TLS config = %#v, want nil", config.TLS)
	}
}

func TestNewServiceConfiguresHTTPSSkipVerifyExternalRegistryForContainerd(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Registry: v1alpha1.RegistryConfig{
			External: v1alpha1.ExternalRegistryConfig{
				Enabled:            true,
				Domain:             "registry.example.com",
				Namespace:          "rainbond",
				Username:           "rainbond",
				Password:           "secret",
				Scheme:             "https",
				InsecureSkipVerify: true,
			},
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	cfg := service.installer.registryConfig

	mirror, ok := cfg.Mirrors["registry.example.com"]
	if !ok {
		t.Fatalf("registry mirror missing for external registry: %#v", cfg.Mirrors)
	}
	if got, want := mirror.Endpoint, []string{"https://registry.example.com"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("external registry endpoint = %#v, want %#v", got, want)
	}

	config, ok := cfg.Configs["registry.example.com"]
	if !ok {
		t.Fatalf("registry config missing for external registry: %#v", cfg.Configs)
	}
	if config.TLS == nil || !config.TLS.InsecureSkipVerify {
		t.Fatalf("external registry TLS config = %#v, want insecure skip verify", config.TLS)
	}
}

func TestPrepareLocalOnlineBootstrapsRKE2AndRainbondImagesOnFirstServer(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "localhost",
				Address:         "127.0.0.1",
				InternalAddress: "127.0.0.1",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"localhost"},
			Master: []string{"localhost"},
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "online")
	service.onlineBootstrapDir = t.TempDir()

	var downloaded []struct {
		name string
		dir  string
	}
	service.downloadPackage = func(pkg *packages.Package, outputDir string) error {
		downloaded = append(downloaded, struct {
			name string
			dir  string
		}{
			name: pkg.Name,
			dir:  outputDir,
		})
		return nil
	}

	if err := service.PrepareLocal(); err != nil {
		t.Fatalf("PrepareLocal() error = %v, want nil", err)
	}

	if len(downloaded) == 0 {
		t.Fatal("PrepareLocal() did not attempt to download bootstrap images")
	}

	wantNames := []string{
		"rke2-images.linux-" + detectLocalArch() + ".tar.zst",
		"rainbond-images-" + detectLocalArch() + ".tar.zst",
	}
	if len(downloaded) != len(wantNames) {
		t.Fatalf("PrepareLocal() downloaded %d packages, want %d (%v)", len(downloaded), len(wantNames), wantNames)
	}
	for i, want := range wantNames {
		if got := downloaded[i].name; got != want {
			t.Fatalf("PrepareLocal() downloaded[%d] = %q, want %q", i, got, want)
		}
		if got := downloaded[i].dir; got != service.onlineBootstrapDir {
			t.Fatalf("PrepareLocal() output dir for %q = %q, want %q", got, downloaded[i].dir, service.onlineBootstrapDir)
		}
	}
}

func TestPrepareLocalOnlineMultiArchSelectsMultiArchBootstrapImages(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{{
			Name: "localhost", Address: "127.0.0.1", InternalAddress: "127.0.0.1", User: "root",
		}},
		RoleGroups: v1alpha1.RoleGroups{Master: []string{"localhost"}, Etcd: []string{"localhost"}},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "online", true)
	service.onlineBootstrapDir = t.TempDir()
	var downloaded []string
	service.downloadPackage = func(pkg *packages.Package, outputDir string) error {
		downloaded = append(downloaded, pkg.Name)
		return nil
	}

	if err := service.PrepareLocal(); err != nil {
		t.Fatalf("PrepareLocal() error = %v", err)
	}
	want := []string{
		"rke2-images-multiarch.tar.zst",
		bootstrapRuntimeArchive(detectLocalArch()),
		"rainbond-images-multiarch.tar.zst",
	}
	if len(downloaded) != len(want) {
		t.Fatalf("downloaded = %v, want %v", downloaded, want)
	}
	for i := range want {
		if downloaded[i] != want[i] {
			t.Fatalf("downloaded[%d] = %q, want %q", i, downloaded[i], want[i])
		}
	}
}

func TestPrepareLocalOnlineCalicoSelectsArchitectureSpecificCalicoImage(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{{
			Name: "localhost", Address: "127.0.0.1", InternalAddress: "127.0.0.1", User: "root",
		}},
		RoleGroups: v1alpha1.RoleGroups{Master: []string{"localhost"}, Etcd: []string{"localhost"}},
	}
	cluster.ApplyDefaults()
	cluster.Kubernetes.CNI = "calico"

	service := NewService(cluster, "online")
	service.onlineBootstrapDir = t.TempDir()
	var downloaded []string
	service.downloadPackage = func(pkg *packages.Package, outputDir string) error {
		downloaded = append(downloaded, pkg.Name)
		return nil
	}

	if err := service.PrepareLocal(); err != nil {
		t.Fatalf("PrepareLocal() error = %v", err)
	}
	want := []string{
		"rke2-images.linux-" + detectLocalArch() + ".tar.zst",
		"rke2-images-calico.linux-" + detectLocalArch() + ".tar.zst",
		"rainbond-images-" + detectLocalArch() + ".tar.zst",
	}
	if !reflect.DeepEqual(downloaded, want) {
		t.Fatalf("downloaded = %v, want %v", downloaded, want)
	}
}

func TestPrepareLocalOnlineMultiArchCalicoSelectsMultiArchCalicoImage(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{{
			Name: "localhost", Address: "127.0.0.1", InternalAddress: "127.0.0.1", User: "root",
		}},
		RoleGroups: v1alpha1.RoleGroups{Master: []string{"localhost"}, Etcd: []string{"localhost"}},
	}
	cluster.ApplyDefaults()
	cluster.Kubernetes.CNI = "calico"

	service := NewService(cluster, "online", true)
	service.onlineBootstrapDir = t.TempDir()
	var downloaded []string
	service.downloadPackage = func(pkg *packages.Package, outputDir string) error {
		downloaded = append(downloaded, pkg.Name)
		return nil
	}

	if err := service.PrepareLocal(); err != nil {
		t.Fatalf("PrepareLocal() error = %v", err)
	}
	want := []string{
		"rke2-images-multiarch.tar.zst",
		"rke2-images-calico-multiarch.tar.zst",
		bootstrapRuntimeArchive(detectLocalArch()),
		"rainbond-images-multiarch.tar.zst",
	}
	if !reflect.DeepEqual(downloaded, want) {
		t.Fatalf("downloaded = %v, want %v", downloaded, want)
	}
}

func TestPrepareLocalOnlineRequiresExecutionOnFirstServer(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "master1",
				Address:         "10.0.0.10",
				InternalAddress: "10.0.0.10",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
		},
	}
	cluster.ApplyDefaults()
	cluster.Kubernetes.Version = version.DefaultRKE2Version

	service := NewService(cluster, "online")
	service.onlineBootstrapDir = t.TempDir()

	called := false
	service.downloadPackage = func(pkg *packages.Package, outputDir string) error {
		called = true
		return nil
	}

	if err := service.PrepareLocal(); err == nil {
		t.Fatal("PrepareLocal() = nil, want error when roi is not running on the first server")
	}
	if called {
		t.Fatal("PrepareLocal() attempted bootstrap download despite failing first-server locality check")
	}
}

func TestInstallFirstServerWithConnectionCopiesKubectlToUsrLocalBin(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "node1",
				Address:         "10.0.0.10",
				InternalAddress: "10.0.0.10",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"node1"},
			Master: []string{"node1"},
			Worker: []string{"node1"},
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	service.installServer = func(conn Connection, isFirstServer bool, hostName, internalIP, externalIP string) error {
		return nil
	}
	service.copyKubeconfig = func(conn Connection) error {
		return nil
	}

	conn := &scriptedConnection{
		host:      "node1",
		responses: map[string][]scriptedResponse{},
	}

	if err := service.installFirstServerWithConnection(conn, &cluster.Hosts[0]); err != nil {
		t.Fatalf("installFirstServerWithConnection() error = %v, want nil", err)
	}

	for _, want := range []string{
		"mkdir -p /usr/local/bin",
		"cp /var/lib/rancher/rke2/bin/kubectl /usr/local/bin/kubectl",
		"chmod 755 /usr/local/bin/kubectl",
	} {
		if !containsCommandSubstring(conn.commands, want) {
			t.Fatalf("commands=%v, want substring %q", conn.commands, want)
		}
	}
}

func TestJoinServerURLUsesInternalAddressWhenPublicAddressDiffers(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "master1",
				Address:         "203.0.113.10",
				InternalAddress: "10.0.0.10",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"master1"},
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	got := service.joinServerURL(cluster.GetFirstServer())
	if want := "https://10.0.0.10:9345"; got != want {
		t.Fatalf("joinServerURL() = %q, want %q", got, want)
	}
	if strings.Contains(got, "203.0.113.10") {
		t.Fatalf("joinServerURL() = %q, must not use public SSH address for RKE2 join", got)
	}
}

func TestJoinServerURLUsesConfiguredRegistrationAddress(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Kubernetes: v1alpha1.KubernetesConfig{
			RegistrationAddress: "rke2.internal.example",
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	got := service.joinServerURL(&v1alpha1.HostConfig{
		Address:         "203.0.113.10",
		InternalAddress: "10.0.0.10",
	})
	if want := "https://rke2.internal.example:9345"; got != want {
		t.Fatalf("joinServerURL() = %q, want %q", got, want)
	}
}

func TestJoinServerURLFormatsIPv6RegistrationAddress(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Kubernetes: v1alpha1.KubernetesConfig{
			RegistrationAddress: "2001:db8::100",
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	if got, want := service.joinServerURL(nil), "https://[2001:db8::100]:9345"; got != want {
		t.Fatalf("joinServerURL() = %q, want %q", got, want)
	}
}

func TestNewServiceAddsRegistrationAddressToServerTLSSANs(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Kubernetes: v1alpha1.KubernetesConfig{
			RegistrationAddress: "rke2.internal.example",
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	got := service.installer.serverConfig.TLSSans
	if len(got) != 1 || got[0] != "rke2.internal.example" {
		t.Fatalf("server TLS SANs = %#v, want registration address", got)
	}
}

func TestNewServiceConfiguresCalicoCNI(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Kubernetes: v1alpha1.KubernetesConfig{CNI: "calico"},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	if got, want := service.installer.serverConfig.CNI, "calico"; got != want {
		t.Fatalf("server CNI = %q, want %q", got, want)
	}
}

func TestJoinServerURLFallsBackToAddressWhenInternalAddressMissing(t *testing.T) {
	t.Parallel()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:     "master1",
				Address:  "10.0.0.10",
				User:     "root",
				Password: "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
		},
	}
	cluster.ApplyDefaults()

	service := NewService(cluster, "offline")
	got := service.joinServerURL(cluster.GetFirstServer())
	if want := "https://10.0.0.10:9345"; got != want {
		t.Fatalf("joinServerURL() = %q, want %q", got, want)
	}
}

func TestLabelWorkerNodesLabelsMixedRoleServers(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host:      "master1",
		responses: map[string][]scriptedResponse{},
	}

	workers := []*v1alpha1.HostConfig{
		{Name: "node-1"},
		{Name: "node-2"},
		{Name: "node-4"},
	}

	if err := labelWorkerNodes(conn, workers); err != nil {
		t.Fatalf("labelWorkerNodes() error = %v", err)
	}

	for _, nodeName := range []string{"node-1", "node-2", "node-4"} {
		want := "label node " + nodeName + " node-role.kubernetes.io/worker=true --overwrite"
		if !containsCommandSubstring(conn.commands, want) {
			t.Fatalf("commands=%v, want substring %q", conn.commands, want)
		}
	}
}
