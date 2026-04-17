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
