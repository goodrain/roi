package rke2

import (
	"strings"
	"testing"
)

func TestGenerateServerConfigIncludesEmbeddedRegistryAndStargz(t *testing.T) {
	t.Parallel()

	out, err := GenerateServerConfig(NewDefaultServerConfig("token"))
	if err != nil {
		t.Fatalf("GenerateServerConfig() error = %v, want nil", err)
	}

	for _, want := range []string{
		`snapshotter: "stargz"`,
		`embedded-registry: true`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("GenerateServerConfig() = %q, want substring %q", out, want)
		}
	}
}

func TestGenerateAgentConfigIncludesEmbeddedRegistryAndStargz(t *testing.T) {
	t.Parallel()

	out, err := GenerateAgentConfig(NewDefaultAgentConfig("https://server:9345", "token"))
	if err != nil {
		t.Fatalf("GenerateAgentConfig() error = %v, want nil", err)
	}

	for _, want := range []string{
		`snapshotter: "stargz"`,
		`embedded-registry: true`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("GenerateAgentConfig() = %q, want substring %q", out, want)
		}
	}
}

func TestGenerateRegistryConfigIncludesEmbeddedMirrorRegistries(t *testing.T) {
	t.Parallel()

	out, err := GenerateRegistryConfig(NewDefaultRegistryConfig())
	if err != nil {
		t.Fatalf("GenerateRegistryConfig() error = %v, want nil", err)
	}

	for _, want := range []string{
		`"goodrain.me":`,
		`- "http://goodrain.me"`,
		`"docker.io":`,
		`"registry.cn-hangzhou.aliyuncs.com":`,
		`username: "admin"`,
		`password: "admin1234"`,
		`insecure_skip_verify: true`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("GenerateRegistryConfig() = %q, want substring %q", out, want)
		}
	}
}
