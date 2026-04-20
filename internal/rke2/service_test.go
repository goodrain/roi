package rke2

import (
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

func TestPrepareLocalOnlineBootstrapsOnlyRKE2ImagesOnFirstServer(t *testing.T) {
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

	var downloaded *struct {
		name string
		dir  string
	}
	service.downloadPackage = func(pkg *packages.Package, outputDir string) error {
		downloaded = &struct {
			name string
			dir  string
		}{
			name: pkg.Name,
			dir:  outputDir,
		}
		return nil
	}

	if err := service.PrepareLocal(); err != nil {
		t.Fatalf("PrepareLocal() error = %v, want nil", err)
	}

	if downloaded == nil {
		t.Fatal("PrepareLocal() did not attempt to download bootstrap image")
	}
	if got, want := downloaded.name, "rke2-images.linux-"+detectLocalArch()+".tar.zst"; got != want {
		t.Fatalf("PrepareLocal() downloaded %q, want %q", got, want)
	}
	if got, want := downloaded.dir, service.onlineBootstrapDir; got != want {
		t.Fatalf("PrepareLocal() output dir = %q, want %q", got, want)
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
