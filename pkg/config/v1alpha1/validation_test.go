package v1alpha1

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"strings"
	"testing"
)

func newValidClusterForValidation() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:     "master1",
				Address:  "10.0.0.10",
				User:     "root",
				Password: "secret",
			},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
		},
		Rainbond: RainbondConfig{
			Version: version.RainbondVersion,
		},
	}
}

func TestValidateKubernetesRegistrationAddress(t *testing.T) {
	tests := []struct {
		name    string
		address string
		wantErr bool
	}{
		{name: "empty uses automatic address", address: ""},
		{name: "dns hostname", address: "rke2.internal.example"},
		{name: "single label hostname", address: "rke2-control-plane"},
		{name: "ipv4 address", address: "10.0.0.100"},
		{name: "ipv6 address", address: "2001:db8::100"},
		{name: "url", address: "https://rke2.internal.example", wantErr: true},
		{name: "hostname with port", address: "rke2.internal.example:9345", wantErr: true},
		{name: "path", address: "rke2.internal.example/join", wantErr: true},
		{name: "whitespace", address: " rke2.internal.example", wantErr: true},
		{name: "invalid label", address: "rke2_.internal.example", wantErr: true},
		{name: "leading hyphen", address: "-rke2.internal.example", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := newValidClusterForValidation()
			cluster.Kubernetes.RegistrationAddress = tt.address
			cluster.ApplyDefaults()

			err := cluster.Validate()
			if tt.wantErr {
				if err == nil {
					t.Fatal("Validate() error = nil, want registration address validation error")
				}
				if !strings.Contains(err.Error(), "spec.kubernetes.registrationAddress") {
					t.Fatalf("Validate() error = %v, want registrationAddress field", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() error = %v, want nil", err)
			}
		})
	}
}

func TestValidateStorageRejectsExistingStorageClassWithNFS(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Storage.NFS = NFSConfig{
		Enabled:   true,
		SharePath: "/nfs-data/k8s",
	}
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when nfs and existingStorageClass are both enabled")
	}
	if !strings.Contains(err.Error(), "cannot both be enabled") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}
}

func TestValidateStorageRequiresExistingStorageClassName(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when existingStorageClass name is empty")
	}
	if !strings.Contains(err.Error(), "spec.storage.existingStorageClass.name is required") {
		t.Fatalf("expected missing name error, got %v", err)
	}
}

func TestValidateStorageRejectsExternalNFSRoleGroup(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Storage.NFS = NFSConfig{
		Enabled:   true,
		Server:    "10.0.0.99",
		SharePath: "/volume1/k8s",
	}
	cluster.RoleGroups.NFSServer = []string{"master1"}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when external NFS is configured together with roleGroups.nfs-server")
	}
	if !strings.Contains(err.Error(), "spec.roleGroups.nfs-server") {
		t.Fatalf("expected roleGroups.nfs-server error, got %v", err)
	}
}

func newValidClusterForRegistryValidation() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:     "master1",
				Address:  "10.0.0.10",
				User:     "root",
				Password: "secret",
			},
			{
				Name:     "worker1",
				Address:  "10.0.0.11",
				User:     "root",
				Password: "secret",
			},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1"},
		},
		Rainbond: RainbondConfig{
			Version: version.RainbondVersion,
		},
	}
}

func newValidMultiNodeClusterForValidation() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:            "master1",
				Address:         "10.0.0.10",
				InternalAddress: "10.0.0.10",
				User:            "root",
				Password:        "secret",
			},
			{
				Name:            "worker1",
				Address:         "10.0.0.11",
				InternalAddress: "10.0.0.11",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1"},
		},
		Rainbond: RainbondConfig{
			Version: version.RainbondVersion,
		},
	}
}

func TestValidateRegistryRequiresExternalRegistryFields(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Registry.External = ExternalRegistryConfig{
		Enabled: true,
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when external registry fields are missing")
	}
	for _, want := range []string{
		"spec.registry.external.domain is required",
		"spec.registry.external.namespace is required",
		"spec.registry.external.username is required",
		"spec.registry.external.password is required",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected error to contain %q, got %v", want, err)
		}
	}
}

func TestValidateRegistryRejectsUnsupportedExternalRegistryScheme(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Registry.External = ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "registry.example.com",
		Namespace: "rainbond",
		Username:  "rainbond",
		Password:  "secret",
		Scheme:    "ftp",
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when external registry scheme is unsupported")
	}
	if !strings.Contains(err.Error(), "spec.registry.external.scheme") {
		t.Fatalf("expected scheme validation error, got %v", err)
	}
}

func TestValidateRegistryRejectsHTTPWithInsecureSkipVerify(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Registry.External = ExternalRegistryConfig{
		Enabled:            true,
		Domain:             "registry.example.com",
		Namespace:          "rainbond",
		Username:           "rainbond",
		Password:           "secret",
		Scheme:             "http",
		InsecureSkipVerify: true,
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when HTTP registry sets insecureSkipVerify")
	}
	if !strings.Contains(err.Error(), "insecureSkipVerify only applies to HTTPS") {
		t.Fatalf("expected insecureSkipVerify validation error, got %v", err)
	}
}

func TestValidateRegistryRejectsExternalRegistryDomainWithScheme(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Registry.External = ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "http://registry.example.com",
		Namespace: "rainbond",
		Username:  "rainbond",
		Password:  "secret",
		Scheme:    "http",
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when external registry domain includes a URL scheme")
	}
	if !strings.Contains(err.Error(), "domain must not include http:// or https://") {
		t.Fatalf("expected domain scheme validation error, got %v", err)
	}
}

func TestValidateDatabaseRejectsImplicitLocalPathForMultiNodeMySQLPersistence(t *testing.T) {
	cluster := newValidMultiNodeClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Database.MySQL.MasterPassword = "RootPassword123!"
	cluster.Database.MySQL.ReplicationPassword = "ReplPassword123!"

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when multi-node MySQL would fall back to local-path storage")
	}
	if !strings.Contains(err.Error(), "spec.database.mysql: multi-node MySQL persistence requires a shared storage source") {
		t.Fatalf("expected shared storage source error, got %v", err)
	}
}

func TestValidateDatabaseRejectsComponentSpecificStorageClassForMySQL(t *testing.T) {
	cluster := newValidMultiNodeClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Database.MySQL.MasterPassword = "RootPassword123!"
	cluster.Database.MySQL.ReplicationPassword = "ReplPassword123!"
	cluster.Database.MySQL.Persistence.StorageClass = "ceph-rbd"

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when MySQL persistence.storageClass is specified")
	}
	if !strings.Contains(err.Error(), "spec.database.mysql.persistence.storageClass") {
		t.Fatalf("expected component storage class validation error, got %v", err)
	}
}

func TestValidateDatabaseAllowsDisabledPersistenceForMultiNodeMySQL(t *testing.T) {
	cluster := newValidMultiNodeClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Database.MySQL.MasterPassword = "RootPassword123!"
	cluster.Database.MySQL.ReplicationPassword = "ReplPassword123!"
	disabled := false
	cluster.Database.MySQL.Persistence.Enabled = &disabled

	cluster.ApplyDefaults()
	if err := cluster.Validate(); err != nil {
		t.Fatalf("expected validation to pass when MySQL persistence is disabled, got %v", err)
	}
}

func TestValidateDatabaseAllowsMultiNodeMySQLWithNFSStorageClass(t *testing.T) {
	cluster := newValidMultiNodeClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Database.MySQL.MasterPassword = "RootPassword123!"
	cluster.Database.MySQL.ReplicationPassword = "ReplPassword123!"
	cluster.Storage.NFS = NFSConfig{
		Enabled:   true,
		SharePath: "/nfs-data/k8s",
		StorageClass: NFSSCConfig{
			Enabled: true,
		},
	}
	cluster.RoleGroups.NFSServer = []string{"worker1"}

	cluster.ApplyDefaults()
	if err := cluster.Validate(); err != nil {
		t.Fatalf("expected validation to pass with NFS storage class enabled, got %v", err)
	}
}

func TestValidateDatabaseAllowsMultiNodeMySQLWithExistingStorageClass(t *testing.T) {
	cluster := newValidMultiNodeClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Database.MySQL.MasterPassword = "RootPassword123!"
	cluster.Database.MySQL.ReplicationPassword = "ReplPassword123!"
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	cluster.ApplyDefaults()
	if err := cluster.Validate(); err != nil {
		t.Fatalf("expected validation to pass with existing storage class, got %v", err)
	}
}

func TestValidateRoleGroupsRejectsMultiNodeClusterWithoutWorker(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.1", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.2", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1"},
			Master: []string{"node1", "node2"},
		},
		Rainbond: RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when multi-node cluster has no worker nodes")
	}
	if !strings.Contains(err.Error(), "spec.roleGroups.worker") {
		t.Fatalf("expected worker validation error, got %v", err)
	}
}

func TestValidateRoleGroupsRejectsEvenEtcdCount(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.1", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.2", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1", "node2"},
			Master: []string{"node1"},
			Worker: []string{"node2"},
		},
		Rainbond: RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when etcd count is even")
	}
	if !strings.Contains(err.Error(), "odd number of nodes") {
		t.Fatalf("expected odd etcd validation error, got %v", err)
	}
}

func TestValidateRoleGroupsRejectsDuplicateGatewayNode(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.1", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.2", User: "root", Password: "secret"},
			{Name: "node3", Address: "10.0.0.3", InternalAddress: "10.0.0.3", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:       []string{"node1", "node2", "node3"},
			Master:     []string{"node1", "node2", "node3"},
			Worker:     []string{"node1", "node2", "node3"},
			RbdGateway: []string{"node1", "node1", "node2"},
		},
		Rainbond: RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when roleGroups.rbd-gateway contains duplicate nodes")
	}
	if !strings.Contains(err.Error(), "spec.roleGroups.rbd-gateway: duplicate node 'node1'") {
		t.Fatalf("expected duplicate gateway node error, got %v", err)
	}
}

func TestValidateHostsRejectsMissingInternalAddressForMultiNode(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", User: "root", Password: "secret"},
			{Name: "node3", Address: "10.0.0.3", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1", "node2", "node3"},
			Master: []string{"node1"},
			Worker: []string{"node2", "node3"},
		},
		Kubernetes: KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Rainbond:   RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when internalAddress is missing for multi-node hosts")
	}
	if !strings.Contains(err.Error(), "internalAddress is required") {
		t.Fatalf("expected missing internalAddress error, got %v", err)
	}
}

func TestValidateKubernetesRejectsUnsupportedCNI(t *testing.T) {
	cluster := &Cluster{
		Kubernetes: KubernetesConfig{
			Version: "v1.31.6+rke2r1",
			CNI:     "weave",
		},
	}

	err := cluster.validateKubernetes()
	if err == nil {
		t.Fatal("validateKubernetes() error = nil, want unsupported CNI validation failure")
	}
	if !strings.Contains(err.Error(), "spec.kubernetes.cni") {
		t.Fatalf("validateKubernetes() error = %v, want CNI validation error", err)
	}
}

func TestValidateKubernetesAcceptsSupportedCNIs(t *testing.T) {
	for _, cni := range []string{"canal", "calico", "cilium", "flannel", "none", "multus,calico"} {
		t.Run(cni, func(t *testing.T) {
			cluster := &Cluster{Kubernetes: KubernetesConfig{Version: "v1.31.6+rke2r1", CNI: cni}}
			if err := cluster.validateKubernetes(); err != nil {
				t.Fatalf("validateKubernetes() error = %v, want nil", err)
			}
		})
	}
}

func TestValidateKubernetesAllowsEmptyCNIForDefaulting(t *testing.T) {
	cluster := &Cluster{Kubernetes: KubernetesConfig{Version: "v1.31.6+rke2r1"}}
	if err := cluster.validateKubernetes(); err != nil {
		t.Fatalf("validateKubernetes() error = %v, want nil", err)
	}
}

func TestValidateHostsRejectsDuplicateInternalAddress(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "node3", Address: "10.0.0.3", InternalAddress: "10.0.0.30", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1", "node2", "node3"},
			Master: []string{"node1"},
			Worker: []string{"node2", "node3"},
		},
		Kubernetes: KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Rainbond:   RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when internalAddress values are duplicated")
	}
	if !strings.Contains(err.Error(), "duplicate internalAddress") {
		t.Fatalf("expected duplicate internalAddress error, got %v", err)
	}
}

func TestValidateHostsRejectsMultipleBootstrapNodes(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", User: "root", Password: "secret", Bootstrap: true},
			{Name: "node2", Address: "10.0.0.2", User: "root", Password: "secret", Bootstrap: true},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1"},
			Master: []string{"node1"},
			Worker: []string{"node2"},
		},
		Rainbond: RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when multiple bootstrap hosts are configured")
	}
	if !strings.Contains(err.Error(), "only one host may set bootstrap: true") {
		t.Fatalf("expected bootstrap multiplicity error, got %v", err)
	}
}

func TestValidateRoleGroupsRejectsBootstrapHostWithoutFullRoles(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", User: "root", Password: "secret", Bootstrap: true},
			{Name: "node2", Address: "10.0.0.2", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node2"},
			Master: []string{"node1"},
		},
		Rainbond: RainbondConfig{Version: version.RainbondVersion},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when bootstrap host is not full-role")
	}
	if !strings.Contains(err.Error(), "bootstrap host must belong to both roleGroups.etcd and roleGroups.master") {
		t.Fatalf("expected bootstrap full-role error, got %v", err)
	}
}
