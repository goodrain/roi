package v1alpha1

import (
	"fmt"
	"os"
)

// GenerateConfigTemplate generates a configuration template based on type
func GenerateConfigTemplate(templateType string) (*Cluster, error) {
	switch templateType {
	case "single", "single-node":
		return generateSingleNodeTemplate(), nil
	case "three-nodes", "three":
		return generateThreeNodesTemplate(), nil
	case "production", "prod":
		return generateProductionTemplate(), nil
	default:
		return nil, fmt.Errorf("unknown template type: %s (valid types: single, three-nodes, production)", templateType)
	}
}

// generateSingleNodeTemplate generates a single-node configuration template
func generateSingleNodeTemplate() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
		{
			Name:            "node1",
			Address:         "192.168.1.10", // CHANGEME
			InternalAddress: "192.168.1.10", // CHANGEME
			User:            "root",
			Password:        "changeme",      // CHANGEME
			Port:            22,
	},
	},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1"},
			Master: []string{"node1"},
			Worker: []string{"node1"},
	},
		System: SystemConfig{
			Timezone: "Asia/Shanghai",
			NtpServers: []string{
				"ntp.aliyun.com",
		},
	},
		Kubernetes: KubernetesConfig{
			Version: "v1.30.4+rke2r1",
			Mirror:  "cn",
		},
		Storage: StorageConfig{
			LVM: LVMConfig{Enabled: false},
			NFS: NFSConfig{Enabled: false},
	},
		Registry: RegistryConfig{
			Harbor: HarborConfig{Enabled: false},
	},
		Database: DatabaseConfig{
			MySQL: MySQLConfig{Enabled: false},
	},
		Rainbond: RainbondConfig{
			Version:   "v6.3.4-release",
			Namespace: "rbd-system",
			ImageHub: ImageHubConfig{
				Enable: false, // Use built-in
			},
		},
	}
}

// generateThreeNodesTemplate generates a three-node configuration template
func generateThreeNodesTemplate() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:            "node1",
				Address:         "192.168.1.10", // CHANGEME
				InternalAddress: "192.168.1.10", // CHANGEME
				User:            "root",
				Password:        "changeme",      // CHANGEME
		},
			{
				Name:            "node2",
				Address:         "192.168.1.11", // CHANGEME
				InternalAddress: "192.168.1.11", // CHANGEME
				User:            "root",
				Password:        "changeme",      // CHANGEME
		},
			{
				Name:            "node3",
				Address:         "192.168.1.12", // CHANGEME
				InternalAddress: "192.168.1.12", // CHANGEME
				User:            "root",
				Password:        "changeme",      // CHANGEME
		},
	},
		RoleGroups: RoleGroups{
			Etcd:      []string{"node1", "node2", "node3"},
			Master:    []string{"node1", "node2", "node3"},
			Worker:    []string{"node1", "node2", "node3"},
			Gateway:   []string{"node1", "node2"},
			Chaos:     []string{"node3"},
			NFSServer: []string{"node2"},
	},
		System: SystemConfig{
			Timezone: "Asia/Shanghai",
			NtpServers: []string{
				"ntp.aliyun.com",
		},
	},
		Kubernetes: KubernetesConfig{
			Version: "v1.30.4+rke2r1",
			Mirror:  "cn",
		},
		Storage: StorageConfig{
			LVM: LVMConfig{
				Enabled: true,
				Configs: map[string]NodeLVMConfig{
				"node2": {
					Devices: []string{"/dev/sdb"}, // CHANGEME
					VGName:  "data",
					LVs: []LogicalVolume{
						{
						Name:      "nfs",
						Size:      "200G",
						MountPath: "/share/kubernetes",
					},
				},
			},
			},
		},
			NFS: NFSConfig{
				Enabled:   true,
				SharePath: "/share/kubernetes",
				StorageClass: NFSSCConfig{
				Name:          "nfs-storage",
				IsDefault:     true,
				ReclaimPolicy: "Delete",
			},
		},
	},
		Registry: RegistryConfig{
			Harbor: HarborConfig{Enabled: false}, // Use built-in for simplicity
	},
		Database: DatabaseConfig{
			MySQL: MySQLConfig{Enabled: false}, // Use built-in for simplicity
	},
		Rainbond: RainbondConfig{
			Version:   "v6.3.4-release",
			Namespace: "rbd-system",
			ImageHub: ImageHubConfig{
				Enable: false,
			},
		},
	}
}

// generateProductionTemplate generates a full production configuration template
func generateProductionTemplate() *Cluster {
	harborValues := make(map[string]interface{})
	harborValues["expose"] = map[string]interface{}{
		"type": "nodePort",
		"tls": map[string]interface{}{
		"enabled":    true,
		"certSource": "auto",
	},
		"nodePort": map[string]interface{}{
		"ports": map[string]interface{}{
			"http":  30002,
			"https": 30003,
	},
	},
	}
	harborValues["externalURL"] = "https://harbor.example.com:30003" // CHANGEME
	harborValues["persistence"] = map[string]interface{}{
		"enabled": true,
		"persistentVolumeClaim": map[string]interface{}{
		"registry": map[string]interface{}{
			"storageClass": "nfs-storage",
			"size":         "200Gi",
	},
		"database": map[string]interface{}{
			"storageClass": "nfs-storage",
			"size":         "10Gi",
	},
		"redis": map[string]interface{}{
			"storageClass": "nfs-storage",
			"size":         "10Gi",
	},
		"trivy": map[string]interface{}{
			"storageClass": "nfs-storage",
			"size":         "20Gi",
	},
	},
	}
	harborValues["harborAdminPassword"] = "Harbor12345" // CHANGEME
	harborValues["trivy"] = map[string]interface{}{
		"enabled": true,
	}

	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:            "master1",
				Address:         "192.168.1.10", // CHANGEME
				InternalAddress: "192.168.1.10",
				User:            "root",
				Password:        "changeme",      // CHANGEME
				Labels: map[string]string{
				"node-role": "master",
			},
		},
			{
				Name:            "master2",
				Address:         "192.168.1.11", // CHANGEME
				InternalAddress: "192.168.1.11",
				User:            "root",
				Password:        "changeme",      // CHANGEME
				Labels: map[string]string{
				"node-role": "master",
			},
		},
			{
				Name:            "master3",
				Address:         "192.168.1.12", // CHANGEME
				InternalAddress: "192.168.1.12",
				User:            "root",
				Password:        "changeme",      // CHANGEME
				Labels: map[string]string{
				"node-role": "master",
			},
		},
			{
				Name:            "worker1",
				Address:         "192.168.1.13", // CHANGEME
				InternalAddress: "192.168.1.13",
				User:            "root",
				Password:        "changeme",      // CHANGEME
				Labels: map[string]string{
				"node-role": "worker",
			},
		},
			{
				Name:            "worker2",
				Address:         "192.168.1.14", // CHANGEME
				InternalAddress: "192.168.1.14",
				User:            "root",
				Password:        "changeme",      // CHANGEME
				Labels: map[string]string{
				"node-role": "worker",
			},
		},
	},
		RoleGroups: RoleGroups{
			Etcd:      []string{"master1", "master2", "master3"},
			Master:    []string{"master1", "master2", "master3"},
			Worker:    []string{"worker1", "worker2"},
			Gateway:   []string{"master1", "master2"},
			Chaos:     []string{"worker1"},
			NFSServer: []string{"master2"},
			Registry:  []string{"master1"},
	},
		System: SystemConfig{
			Timezone: "Asia/Shanghai",
			NtpServers: []string{
				"ntp.aliyun.com",
				"time1.cloud.tencent.com",
		},
	},
		Kubernetes: KubernetesConfig{
			Version: "v1.30.4+rke2r1",
			Mirror:  "cn",
		},
		Storage: StorageConfig{
			LVM: LVMConfig{
				Enabled: true,
				Configs: map[string]NodeLVMConfig{
				"master1": {
					Devices: []string{"/dev/sdb"}, // CHANGEME
					VGName:  "rainbond",
					LVs: []LogicalVolume{
						{Name: "containerd", Size: "100G", MountPath: "/var/lib/containerd"},
						{Name: "rancher", Size: "50G", MountPath: "/var/lib/rancher"},
				},
			},
				"master2": {
					Devices: []string{"/dev/sdb", "/dev/sdc"}, // CHANGEME
					VGName:  "data",
					LVs: []LogicalVolume{
						{Name: "containerd", Size: "100G", MountPath: "/var/lib/containerd"},
						{Name: "nfs", Size: "500G", MountPath: "/share/kubernetes"},
				},
			},
				"master3": {
					Devices: []string{"/dev/sdb"}, // CHANGEME
					VGName:  "rainbond",
					LVs: []LogicalVolume{
						{Name: "containerd", Size: "100G", MountPath: "/var/lib/containerd"},
				},
			},
				"worker1": {
					Devices: []string{"/dev/sdb"}, // CHANGEME
					VGName:  "rainbond",
					LVs: []LogicalVolume{
						{Name: "containerd", Size: "200G", MountPath: "/var/lib/containerd"},
				},
			},
				"worker2": {
					Devices: []string{"/dev/sdb"}, // CHANGEME
					VGName:  "rainbond",
					LVs: []LogicalVolume{
						{Name: "containerd", Size: "200G", MountPath: "/var/lib/containerd"},
				},
			},
			},
		},
			NFS: NFSConfig{
				Enabled:   true,
				SharePath: "/share/kubernetes",
				StorageClass: NFSSCConfig{
				Name:            "nfs-storage",
				IsDefault:       true,
				ReclaimPolicy:   "Delete",
				ArchiveOnDelete: false,
			},
		},
	},
		Registry: RegistryConfig{
			Harbor: HarborConfig{
				Enabled: true,
				Version: "v2.11.0",
				HelmChart: HarborHelmConfig{
				Version: "1.14.0",
				Values:  harborValues,
			},
		},
	},
		Database: DatabaseConfig{
			MySQL: MySQLConfig{
				Enabled:             true,
				MasterPassword:      "RootPassword123!", // CHANGEME
				ReplicationPassword: "ReplPassword123!", // CHANGEME
				Persistence: MySQLPersistence{
				Enabled:      true,
				StorageClass: "nfs-storage",
				Size:         "50Gi",
			},
		},
	},
		Rainbond: RainbondConfig{
			Version:   "v6.3.4-release",
			Namespace: "rbd-system",
			ImageHub: ImageHubConfig{
				Enable:    true,
				Domain:    "harbor.example.com:30003", // CHANGEME
				Namespace: "rainbond",
				Username:  "admin",
				Password:  "Harbor12345", // CHANGEME
			},
		},
	}
}

// SaveConfigTemplate saves a configuration template to a file with comments
func SaveConfigTemplate(cluster *Cluster, path string) error {
	// Marshal to YAML
	data, err := MarshalYAML(cluster)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// Add header comment
	header := `# Rainbond Cluster Configuration (v1alpha1)
#
# This is a template configuration file. Please modify the values marked with "CHANGEME"
# before using it for deployment.
#
# For more information:
#   - Configuration Guide: https://www.rainbond.com/docs/installation/config
#   - Examples: https://github.com/goodrain/rainbond-offline-installer/tree/main/examples/v1alpha1
#
` + "---\n"

	fullData := append([]byte(header), data...)

	// Write to file
	if err := os.WriteFile(path, fullData, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}
