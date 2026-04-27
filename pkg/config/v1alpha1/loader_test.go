package v1alpha1

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigRejectsLegacyLVMConfiguration(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "cluster.yaml")
	config := `hosts:
  - name: node1
    address: 10.0.0.1
    internalAddress: 10.0.0.1
    user: root
    password: secret
roleGroups:
  etcd: [node1]
  master: [node1]
  worker: [node1]
storage:
  lvm:
    enabled: true
    nodeDevices:
      node1:
        - /dev/sdb
rainbond:
  version: v6.7.1
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err := LoadConfig(configPath)
	if err == nil {
		t.Fatal("LoadConfig() error = nil, want legacy LVM configuration rejection")
	}
	if !strings.Contains(err.Error(), "storage.lvm is no longer supported") {
		t.Fatalf("LoadConfig() error = %v, want unsupported LVM message", err)
	}
}

func TestLoadConfigRequiresExplicitNFSRoleForInternalNFS(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "cluster.yaml")
	config := `hosts:
  - name: master1
    address: 10.0.0.1
    internalAddress: 10.0.0.1
    user: root
    password: secret
roleGroups:
  etcd: [master1]
  master: [master1]
  worker: [master1]
storage:
  nfs:
    enabled: true
    sharePath: /nfs-data/k8s
    storageClass:
      enabled: true
rainbond:
  version: v6.7.1
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err := LoadConfig(configPath)
	if err == nil {
		t.Fatal("LoadConfig() error = nil, want explicit roleGroups.nfs-server validation failure")
	}
	if !strings.Contains(err.Error(), "roleGroups.nfs-server") {
		t.Fatalf("LoadConfig() error = %v, want roleGroups.nfs-server validation message", err)
	}
}

func TestLoadConfigUsesRoleGroupsNFSForInternalNFS(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "cluster.yaml")
	config := `hosts:
  - name: master1
    address: 10.0.0.1
    internalAddress: 10.0.0.1
    user: root
    password: secret
  - name: worker1
    address: 10.0.0.2
    internalAddress: 10.0.0.2
    user: root
    password: secret
roleGroups:
  etcd: [master1]
  master: [master1]
  worker: [worker1]
  nfs-server: [worker1]
storage:
  nfs:
    enabled: true
    sharePath: /nfs-data/k8s
    storageClass:
      enabled: true
rainbond:
  version: v6.7.1
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cluster, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}

	nfsHost := cluster.GetNFSServerHost()
	if nfsHost == nil || nfsHost.Name != "worker1" {
		t.Fatalf("expected worker1 to be used as the internal NFS node, got %#v", nfsHost)
	}
	if !cluster.HasRole("worker1", "nfs-server") {
		t.Fatalf("expected worker1 to expose the nfs-server role in helpers")
	}
}

func TestLoadConfigRejectsExternalNFSWithRoleGroupsNFS(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "cluster.yaml")
	config := `hosts:
  - name: master1
    address: 10.0.0.1
    internalAddress: 10.0.0.1
    user: root
    password: secret
roleGroups:
  etcd: [master1]
  master: [master1]
  worker: [master1]
  nfs-server: [master1]
storage:
  nfs:
    enabled: true
    server: 10.0.0.100
    sharePath: /volume1/k8s
    storageClass:
      enabled: true
rainbond:
  version: v6.7.1
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err := LoadConfig(configPath)
	if err == nil {
		t.Fatal("LoadConfig() error = nil, want external NFS roleGroups.nfs-server rejection")
	}
	if !strings.Contains(err.Error(), "roleGroups.nfs-server") {
		t.Fatalf("LoadConfig() error = %v, want roleGroups.nfs-server validation message", err)
	}
}
