package v1alpha1

import (
	"fmt"
	"os"

	"github.com/rainbond/rainbond-offline-installer/pkg/constants"
)

// boolPtr returns a pointer to a bool value
func boolPtr(b bool) *bool {
	return &b
}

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
		Kubernetes: KubernetesConfig{
			Version: constants.DefaultRKE2Version,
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
			Version: constants.DefaultRainbondVersion,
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
			Etcd:       []string{"node1", "node2", "node3"},
			Master:     []string{"node1", "node2", "node3"},
			Worker:     []string{"node1", "node2", "node3"},
			NFSServer:  []string{"node2"},
			RbdGateway: []string{"node1", "node2"},
			RbdChaos:   []string{"node3"},
		},
		Kubernetes: KubernetesConfig{
			Version: constants.DefaultRKE2Version,
			Mirror:  "cn",
		},
		Storage: StorageConfig{
			LVM: LVMConfig{
				Enabled:            true,
				Devices:            []string{}, // Empty for auto-scan
				RKE2Percentage:     70,         // 70% for RKE2
				RainbondPercentage: 30,         // 30% for Rainbond
			},
			NFS: NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
				StorageClass: NFSSCConfig{
					Enabled: true,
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
			Version: constants.DefaultRainbondVersion,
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
				Password:        "changeme", // CHANGEME
			},
			{
				Name:            "master2",
				Address:         "192.168.1.11", // CHANGEME
				InternalAddress: "192.168.1.11",
				User:            "root",
				Password:        "changeme", // CHANGEME
			},
			{
				Name:            "master3",
				Address:         "192.168.1.12", // CHANGEME
				InternalAddress: "192.168.1.12",
				User:            "root",
				Password:        "changeme", // CHANGEME
			},
			{
				Name:            "worker1",
				Address:         "192.168.1.13", // CHANGEME
				InternalAddress: "192.168.1.13",
				User:            "root",
				Password:        "changeme", // CHANGEME
			},
			{
				Name:            "worker2",
				Address:         "192.168.1.14", // CHANGEME
				InternalAddress: "192.168.1.14",
				User:            "root",
				Password:        "changeme", // CHANGEME
			},
		},
		RoleGroups: RoleGroups{
			Etcd:       []string{"master1", "master2", "master3"},
			Master:     []string{"master1", "master2", "master3"},
			Worker:     []string{"worker1", "worker2"},
			NFSServer:  []string{"master2"},
			RbdGateway: []string{"master1", "master2"},
			RbdChaos:   []string{"worker1"},
			Registry:   []string{"master1"},
		},
		Kubernetes: KubernetesConfig{
			Version: constants.DefaultRKE2Version,
			Mirror:  "cn",
		},
		Storage: StorageConfig{
			LVM: LVMConfig{
				Enabled:            true,
				Devices:            []string{}, // Empty for auto-scan all available disks
				RKE2Percentage:     70,         // 70% for RKE2
				RainbondPercentage: 30,         // 30% for Rainbond
				// Or use fixed sizes:
				// RKE2Size:     "200G",
				// RainbondSize: "100G",
			},
			NFS: NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
				StorageClass: NFSSCConfig{
					Enabled: true,
				},
			},
	},
		Registry: RegistryConfig{
			Harbor: HarborConfig{
				Enabled: true,
				Version: constants.DefaultHarborVersion,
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
				Enabled:      boolPtr(true),
				StorageClass: "nfs-storage",
				Size:         "50Gi",
			},
		},
	},
		Rainbond: RainbondConfig{
			Version: constants.DefaultRainbondVersion,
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
