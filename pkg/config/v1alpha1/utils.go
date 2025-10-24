package v1alpha1

import (
	"os"

	"gopkg.in/yaml.v3"
)

// MarshalYAML marshals the cluster configuration to YAML
func MarshalYAML(c *Cluster) ([]byte, error) {
	return yaml.Marshal(c)
}

// UnmarshalYAML unmarshals YAML data to cluster configuration
func UnmarshalYAML(data []byte) (*Cluster, error) {
	var cluster Cluster
	if err := yaml.Unmarshal(data, &cluster); err != nil {
		return nil, err
	}
	return &cluster, nil
}

// WriteFile writes data to a file
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

// ReadFile reads data from a file
func ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}
