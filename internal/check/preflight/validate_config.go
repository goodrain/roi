package preflight

import "github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"

// ConfigValidator validates cluster topology and local configuration constraints.
type ConfigValidator struct {
	cluster *v1alpha1.Cluster
}

// NewConfigValidator creates a config validator.
func NewConfigValidator(cluster *v1alpha1.Cluster) *ConfigValidator {
	return &ConfigValidator{cluster: cluster}
}

// Name returns the validator name.
func (v *ConfigValidator) Name() string {
	return "config"
}

// Validate validates cluster configuration and converts errors into report blockers.
func (v *ConfigValidator) Validate(report *Report) error {
	if v == nil || v.cluster == nil {
		return nil
	}

	if err := v.cluster.Validate(); err != nil {
		report.AddBlocker("config.invalid", "", err.Error())
	}

	return nil
}
