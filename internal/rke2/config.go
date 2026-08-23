package rke2

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/templates"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// GenerateServerConfig generates RKE2 server configuration
func GenerateServerConfig(cfg *ServerConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("server config is nil")
	}

	var buf bytes.Buffer
	if err := templates.ServerConfigTemplate.Execute(&buf, cfg); err != nil {
		return "", fmt.Errorf("failed to execute server config template: %w", err)
	}

	return buf.String(), nil
}

// GenerateAgentConfig generates RKE2 agent configuration
func GenerateAgentConfig(cfg *AgentConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("agent config is nil")
	}

	var buf bytes.Buffer
	if err := templates.AgentConfigTemplate.Execute(&buf, cfg); err != nil {
		return "", fmt.Errorf("failed to execute agent config template: %w", err)
	}

	return buf.String(), nil
}

// GenerateRegistryConfig generates RKE2 registry configuration
func GenerateRegistryConfig(cfg *RegistryConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("registry config is nil")
	}

	var buf bytes.Buffer
	if err := templates.RegistryConfigTemplate.Execute(&buf, cfg); err != nil {
		return "", fmt.Errorf("failed to execute registry config template: %w", err)
	}

	return buf.String(), nil
}

// GenerateRainbondConfig generates Rainbond-specific RKE2 configuration
func GenerateRainbondConfig() (string, error) {
	var buf bytes.Buffer
	if err := templates.RainbondConfigTemplate.Execute(&buf, nil); err != nil {
		return "", fmt.Errorf("failed to execute rainbond config template: %w", err)
	}

	return buf.String(), nil
}

// GenerateCalicoNodeAddressConfig returns the HelmChartConfig that makes
// Calico select the Kubernetes NodeInternalIP as its underlay address.
func GenerateCalicoNodeAddressConfig() string {
	return templates.CalicoNodeAddressConfig
}

// NewDefaultServerConfig creates a default server configuration
func NewDefaultServerConfig(token string) *ServerConfig {
	if token == "" {
		token = RKE2DefaultToken
	}

	return &ServerConfig{
		Token:            token,
		CNI:              "canal",
		EmbeddedRegistry: true,
	}
}

// NewDefaultAgentConfig creates a default agent configuration
func NewDefaultAgentConfig(server, token string) *AgentConfig {
	return &AgentConfig{
		Server:           server,
		Token:            token,
		EmbeddedRegistry: true,
		NodeLabels:       []string{},
		NodeTaints:       []string{},
	}
}

// NewDefaultRegistryConfig creates a default private registry configuration for Rainbond
func NewDefaultRegistryConfig() *RegistryConfig {
	return &RegistryConfig{
		Mirrors: map[string]Mirror{
			"goodrain.me": {
				Endpoint: []string{"http://goodrain.me"},
			},
			"docker.io":                         {},
			"registry.cn-hangzhou.aliyuncs.com": {},
		},
		Configs: map[string]Config{
			"goodrain.me": {
				Auth: &AuthConfig{
					Username: "admin",
					Password: "admin1234",
				},
				TLS: &TLSConfig{
					InsecureSkipVerify: true,
				},
			},
		},
	}
}

// NewRegistryConfigForCluster creates the RKE2 registry configuration for a cluster.
func NewRegistryConfigForCluster(cluster *v1alpha1.Cluster) *RegistryConfig {
	cfg := NewDefaultRegistryConfig()
	if cluster == nil || !cluster.Registry.External.Enabled {
		return cfg
	}

	applyExternalRegistryConfig(cfg, cluster.Registry.External)
	return cfg
}

func applyExternalRegistryConfig(cfg *RegistryConfig, external v1alpha1.ExternalRegistryConfig) {
	domain := strings.TrimSpace(external.Domain)
	if domain == "" {
		return
	}

	scheme := strings.TrimSpace(strings.ToLower(external.Scheme))
	if scheme == "" {
		scheme = "https"
	}

	if cfg.Mirrors == nil {
		cfg.Mirrors = make(map[string]Mirror)
	}
	if cfg.Configs == nil {
		cfg.Configs = make(map[string]Config)
	}

	cfg.Mirrors[domain] = Mirror{
		Endpoint: []string{fmt.Sprintf("%s://%s", scheme, domain)},
	}

	config := Config{
		Auth: &AuthConfig{
			Username: external.Username,
			Password: external.Password,
		},
	}
	if scheme == "https" && external.InsecureSkipVerify {
		config.TLS = &TLSConfig{
			InsecureSkipVerify: true,
		}
	}
	cfg.Configs[domain] = config
}
