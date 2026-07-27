package v1alpha1

import (
	"bytes"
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
	if err := unmarshalYAML(data, &cluster); err != nil {
		return nil, err
	}
	return &cluster, nil
}

func unmarshalYAML(data []byte, target interface{}) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	return decoder.Decode(target)
}

// WriteFile writes data to a file
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

// ReadFile reads data from a file
func ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}
