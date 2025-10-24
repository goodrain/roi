package rke2

import (
	"bytes"
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/templates"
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

// NewDefaultServerConfig creates a default server configuration
func NewDefaultServerConfig(token string) *ServerConfig {
	if token == "" {
		token = RKE2DefaultToken
	}

	return &ServerConfig{
		Token:       token,
		MinimalMode: false,
	}
}

// NewMinimalServerConfig creates a minimal server configuration for single-node installation
func NewMinimalServerConfig(token string) *ServerConfig {
	if token == "" {
		token = RKE2DefaultToken
	}

	return &ServerConfig{
		Token:       token,
		MinimalMode: true,
	}
}

// NewDefaultAgentConfig creates a default agent configuration
func NewDefaultAgentConfig(server, token string) *AgentConfig {
	return &AgentConfig{
		Server:     server,
		Token:      token,
		NodeLabels: []string{},
		NodeTaints: []string{},
	}
}

// NewDefaultRegistryConfig creates a default private registry configuration for Rainbond
func NewDefaultRegistryConfig() *RegistryConfig {
	return &RegistryConfig{
		Mirrors: map[string]Mirror{
			"goodrain.me": {
				Endpoint: []string{"https://goodrain.me"},
			},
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
