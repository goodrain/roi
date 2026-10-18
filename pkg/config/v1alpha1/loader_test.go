package v1alpha1

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnmarshalYAMLParsesKubernetesRegistrationAddress(t *testing.T) {
	var cluster Cluster
	config := []byte(`kubernetes:
  registrationAddress: rke2.internal.example
  cni: calico
`)

	if err := unmarshalYAML(config, &cluster); err != nil {
		t.Fatalf("unmarshalYAML() error = %v, want nil", err)
	}
	if got, want := cluster.Kubernetes.RegistrationAddress, "rke2.internal.example"; got != want {
		t.Fatalf("Kubernetes.RegistrationAddress = %q, want %q", got, want)
	}
	if got, want := cluster.Kubernetes.CNI, "calico"; got != want {
		t.Fatalf("Kubernetes.CNI = %q, want %q", got, want)
	}
}

func TestApplyDefaultsNormalizesKubernetesCNI(t *testing.T) {
	tests := []struct {
		name string
		cni  string
		want string
	}{
		{name: "defaults to canal", want: "canal"},
		{name: "normalizes configured CNI", cni: " CALICO ", want: "calico"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cluster := &Cluster{Kubernetes: KubernetesConfig{CNI: tc.cni}}
			cluster.ApplyDefaults()

			if got := cluster.Kubernetes.CNI; got != tc.want {
				t.Fatalf("Kubernetes.CNI = %q, want %q", got, tc.want)
			}
		})
	}
}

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
  version: ` + version.RainbondVersion + `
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

func TestLoadConfigRejectsUnsupportedRegistryRuntimeFields(t *testing.T) {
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
registry:
  privateRegistry: registry.example.com
  insecureRegistries:
    - registry.example.com
  auths:
    registry.example.com:
      username: rainbond
      password: secret
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err := LoadConfig(configPath)
	if err == nil {
		t.Fatal("LoadConfig() error = nil, want unsupported registry runtime field rejection")
	}
	for _, want := range []string{
		"registry.privateRegistry is no longer supported",
		"registry.insecureRegistries is no longer supported",
		"registry.auths is no longer supported",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("LoadConfig() error = %v, want %q", err, want)
		}
	}
}

func TestLoadConfigRejectsUnknownNFSField(t *testing.T) {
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
  nfs-server: [node1]
storage:
  nfs:
    enable: true
    sharePath: /nfs-data/k8s
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err := LoadConfig(configPath)
	if err == nil {
		t.Fatal("LoadConfig() error = nil, want unknown NFS field rejection")
	}
	for _, want := range []string{"line 14", "field enable not found", "NFSConfig"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("LoadConfig() error = %v, want %q", err, want)
		}
	}
}

func TestUnmarshalYAMLRejectsUnknownStructuredFields(t *testing.T) {
	tests := []struct {
		name       string
		config     string
		field      string
		targetType string
	}{
		{
			name:       "cluster",
			config:     "storag: {}\n",
			field:      "storag",
			targetType: "Cluster",
		},
		{
			name:       "host",
			config:     "hosts:\n  - internalAdress: 10.0.0.1\n",
			field:      "internalAdress",
			targetType: "HostConfig",
		},
		{
			name:       "role groups",
			config:     "roleGroups:\n  nfs-servr: [node1]\n",
			field:      "nfs-servr",
			targetType: "RoleGroups",
		},
		{
			name:       "install mode",
			config:     "installMode:\n  offlinePackageDir: ./offline-packages\n",
			field:      "offlinePackageDir",
			targetType: "InstallModeConfig",
		},
		{
			name:       "install mirrors",
			config:     "installMode:\n  mirrors:\n    rainbon: registry.example.com\n",
			field:      "rainbon",
			targetType: "MirrorsConfig",
		},
		{
			name:       "roi",
			config:     "roi:\n  enterpriseId: enterprise-1\n",
			field:      "enterpriseId",
			targetType: "ROIConfig",
		},
		{
			name:       "kubernetes",
			config:     "kubernetes:\n  miror: cn\n",
			field:      "miror",
			targetType: "KubernetesConfig",
		},
		{
			name:       "storage",
			config:     "storage:\n  existStorageClass: {}\n",
			field:      "existStorageClass",
			targetType: "StorageConfig",
		},
		{
			name:       "storage offline",
			config:     "storage:\n  offline:\n    mountDirectory: /mnt/offline\n",
			field:      "mountDirectory",
			targetType: "StorageOfflineConfig",
		},
		{
			name:       "nfs",
			config:     "storage:\n  nfs:\n    enable: true\n",
			field:      "enable",
			targetType: "NFSConfig",
		},
		{
			name:       "nfs storage class",
			config:     "storage:\n  nfs:\n    storageClass:\n      enable: true\n",
			field:      "enable",
			targetType: "NFSSCConfig",
		},
		{
			name:       "existing storage class",
			config:     "storage:\n  existingStorageClass:\n    storageClassName: nfs-storage\n",
			field:      "storageClassName",
			targetType: "ExistingStorageClassConfig",
		},
		{
			name:       "registry",
			config:     "registry:\n  externl: {}\n",
			field:      "externl",
			targetType: "RegistryConfig",
		},
		{
			name:       "external registry",
			config:     "registry:\n  external:\n    insecureSkipVerfy: true\n",
			field:      "insecureSkipVerfy",
			targetType: "ExternalRegistryConfig",
		},
		{
			name:       "database",
			config:     "database:\n  mysq: {}\n",
			field:      "mysq",
			targetType: "DatabaseConfig",
		},
		{
			name:       "custom database",
			config:     "database:\n  custom:\n    enable: true\n",
			field:      "enable",
			targetType: "CustomDatabaseConfig",
		},
		{
			name:       "database connection",
			config:     "database:\n  custom:\n    console:\n      databse: console\n",
			field:      "databse",
			targetType: "DBConnectionConfig",
		},
		{
			name:       "mysql",
			config:     "database:\n  mysql:\n    replicationPasswrod: secret\n",
			field:      "replicationPasswrod",
			targetType: "MySQLConfig",
		},
		{
			name:       "mysql persistence",
			config:     "database:\n  mysql:\n    persistence:\n      storageClas: nfs-storage\n",
			field:      "storageClas",
			targetType: "MySQLPersistence",
		},
		{
			name:       "rainbond",
			config:     "rainbond:\n  value: {}\n",
			field:      "value",
			targetType: "RainbondConfig",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := UnmarshalYAML([]byte(tt.config))
			if err == nil {
				t.Fatalf("UnmarshalYAML() error = nil, want unknown field %q rejection", tt.field)
			}
			for _, want := range []string{"field " + tt.field + " not found", tt.targetType} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("UnmarshalYAML() error = %v, want %q", err, want)
				}
			}
		})
	}
}

func TestLoadConfigAllowsArbitraryRainbondValues(t *testing.T) {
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
rainbond:
  version: ` + version.RainbondVersion + `
  values:
    customComponent:
      enabled: true
      arbitraryOption: value
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cluster, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v, want nil", err)
	}
	if got := cluster.Rainbond.Values["customComponent"]; got == nil {
		t.Fatal("rainbond.values.customComponent was not loaded")
	}
}

func TestLoadConfigDefaultsExternalRegistrySchemeToHTTPS(t *testing.T) {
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
registry:
  external:
    enabled: true
    domain: registry.example.com
    namespace: rainbond
    username: rainbond
    password: secret
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cluster, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v, want nil", err)
	}

	if got := cluster.Registry.External.Scheme; got != "https" {
		t.Fatalf("registry.external.scheme = %q, want %q", got, "https")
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
  version: ` + version.RainbondVersion + `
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
  version: ` + version.RainbondVersion + `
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
  version: ` + version.RainbondVersion + `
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
