package rainbond

import (
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"helm.sh/helm/v3/pkg/chart"
)

func newTestClusterForRainbond() *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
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
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1"},
		},
		Rainbond: v1alpha1.RainbondConfig{
			Version: "v6.7.4",
		},
	}
}

func TestGenerateHelmValuesFromChartUsesExistingStorageClassEnv(t *testing.T) {
	cluster := newTestClusterForRainbond()
	cluster.Storage.ExistingStorageClass = v1alpha1.ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	values := GenerateHelmValuesFromChart(&chart.Chart{
		Values: map[string]interface{}{
			"operator": map[string]interface{}{},
		},
	}, ConvertClusterToInstallConfig(cluster), cluster)

	if got := findOperatorEnvValue(t, values, "STORAGE_CLASS_NAME"); got != "ceph-rbd" {
		t.Fatalf("expected STORAGE_CLASS_NAME to use existing storage class, got %q", got)
	}
}

func TestGenerateHelmValuesFromChartAddsEnterpriseIDEnv(t *testing.T) {
	cluster := newTestClusterForRainbond()
	cluster.ROI.EnterpriseID = "1234567890abcdef1234567890abcdef"

	values := GenerateHelmValuesFromChart(&chart.Chart{
		Values: map[string]interface{}{
			"operator": map[string]interface{}{},
		},
	}, ConvertClusterToInstallConfig(cluster), cluster)

	if got := findOperatorEnvValue(t, values, "DEPLOY_VERSION"); got != "roi" {
		t.Fatalf("expected DEPLOY_VERSION to remain roi, got %q", got)
	}
	if got := findOperatorEnvValue(t, values, "ENTERPRISE_ID"); got != cluster.ROI.EnterpriseID {
		t.Fatalf("expected ENTERPRISE_ID to equal ROI enterprise ID, got %q", got)
	}
}

func TestGenerateHelmValuesFromChartKeepsExplicitStorageClassEnv(t *testing.T) {
	cluster := newTestClusterForRainbond()
	cluster.Storage.ExistingStorageClass = v1alpha1.ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}
	cluster.Rainbond.Values = map[string]interface{}{
		"operator": map[string]interface{}{
			"env": []interface{}{
				map[string]interface{}{
					"name":  "STORAGE_CLASS_NAME",
					"value": "custom-sc",
				},
			},
		},
	}

	values := GenerateHelmValuesFromChart(&chart.Chart{
		Values: map[string]interface{}{
			"operator": map[string]interface{}{},
		},
	}, ConvertClusterToInstallConfig(cluster), cluster)

	if got := findOperatorEnvValue(t, values, "STORAGE_CLASS_NAME"); got != "custom-sc" {
		t.Fatalf("expected explicit STORAGE_CLASS_NAME to win, got %q", got)
	}
}

func TestGenerateHelmValuesFromChartSkipsStorageClassEnvWhenNFSProvisionerDisabled(t *testing.T) {
	cluster := newTestClusterForRainbond()
	cluster.Storage.NFS = v1alpha1.NFSConfig{
		Enabled:   true,
		SharePath: "/nfs-data/k8s",
	}

	values := GenerateHelmValuesFromChart(&chart.Chart{
		Values: map[string]interface{}{
			"operator": map[string]interface{}{},
		},
	}, ConvertClusterToInstallConfig(cluster), cluster)

	if hasOperatorEnvValue(values, "STORAGE_CLASS_NAME") {
		t.Fatal("expected STORAGE_CLASS_NAME to be omitted when NFS storageClass.enabled is false")
	}
}

func TestGenerateHelmValuesFromChartUsesExternalRegistryImageHub(t *testing.T) {
	cluster := newTestClusterForRainbond()
	cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "image.image.com",
		Namespace: "admin",
		Username:  "admin",
		Password:  "admin",
	}

	values := GenerateHelmValuesFromChart(&chart.Chart{
		Values: map[string]interface{}{
			"operator": map[string]interface{}{},
		},
	}, ConvertClusterToInstallConfig(cluster), cluster)

	imageHub := findClusterMapValue(t, values, "imageHub")
	if enable, _ := imageHub["enable"].(bool); !enable {
		t.Fatalf("expected imageHub.enable to be true, got %#v", imageHub["enable"])
	}
	for key, want := range map[string]string{
		"domain":    "image.image.com",
		"namespace": "admin",
		"username":  "admin",
		"password":  "admin",
	} {
		if got, _ := imageHub[key].(string); got != want {
			t.Fatalf("expected imageHub.%s=%q, got %q", key, want, got)
		}
	}
}

func TestGenerateHelmValuesFromChartExternalRegistryOverridesImageHub(t *testing.T) {
	cluster := newTestClusterForRainbond()
	cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "image.image.com",
		Namespace: "admin",
		Username:  "admin",
		Password:  "admin",
	}
	cluster.Rainbond.Values = map[string]interface{}{
		"Cluster": map[string]interface{}{
			"imageHub": map[string]interface{}{
				"enable":    true,
				"domain":    "old.example.com",
				"namespace": "oldns",
				"username":  "olduser",
				"password":  "oldpass",
			},
		},
	}

	values := GenerateHelmValuesFromChart(&chart.Chart{
		Values: map[string]interface{}{
			"operator": map[string]interface{}{},
		},
	}, ConvertClusterToInstallConfig(cluster), cluster)

	imageHub := findClusterMapValue(t, values, "imageHub")
	if got, _ := imageHub["domain"].(string); got != "image.image.com" {
		t.Fatalf("expected external registry to override imageHub.domain, got %q", got)
	}
}

func findOperatorEnvValue(t *testing.T, values map[string]interface{}, name string) string {
	t.Helper()

	operatorConfig, ok := values["operator"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected operator config, got %#v", values["operator"])
	}

	switch envs := operatorConfig["env"].(type) {
	case []interface{}:
		for _, item := range envs {
			envMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if envName, ok := envMap["name"].(string); ok && envName == name {
				value, _ := envMap["value"].(string)
				return value
			}
		}
	case []map[string]interface{}:
		for _, envMap := range envs {
			if envName, ok := envMap["name"].(string); ok && envName == name {
				value, _ := envMap["value"].(string)
				return value
			}
		}
	default:
		t.Fatalf("expected operator env slice, got %#v", operatorConfig["env"])
	}

	t.Fatalf("expected env %q to exist", name)
	return ""
}

func hasOperatorEnvValue(values map[string]interface{}, name string) bool {
	operatorConfig, ok := values["operator"].(map[string]interface{})
	if !ok {
		return false
	}

	switch envs := operatorConfig["env"].(type) {
	case []interface{}:
		for _, item := range envs {
			envMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if envName, ok := envMap["name"].(string); ok && envName == name {
				return true
			}
		}
	case []map[string]interface{}:
		for _, envMap := range envs {
			if envName, ok := envMap["name"].(string); ok && envName == name {
				return true
			}
		}
	}

	return false
}

func findClusterMapValue(t *testing.T, values map[string]interface{}, key string) map[string]interface{} {
	t.Helper()

	clusterConfig, ok := values["Cluster"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected Cluster config, got %#v", values["Cluster"])
	}

	value, ok := clusterConfig[key].(map[string]interface{})
	if !ok {
		t.Fatalf("expected Cluster.%s map, got %#v", key, clusterConfig[key])
	}

	return value
}
